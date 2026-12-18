package antibot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/feerichnii/go-captcha/v2/slide"
	redis8 "github.com/go-redis/redis/v8"
)

func TestComponentConfig(t *testing.T) {
	for _, cfg := range []Config{
		{FreezeThreshold: -1}, {FreezeTTLs: []time.Duration{0}}, {FreezeTTLs: []time.Duration{time.Minute, time.Second}},
		{FreezeWindow: -time.Second}, {HardRejectScore: math.NaN()}, {ForceStrict: true}, {ForceStrict: true, HardRejectScore: .3, AllowNonBrowser: true},
	} {
		cfg.SecretKey = testKey
		if _, err := New(NewMemoryStore(), cfg); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
	cfg := Config{SecretKey: testKey, FreezeThreshold: 5, ForceStrict: true, HardRejectScore: .3}
	if _, err := New(NewRedisStoreV8(nil), cfg); err == nil {
		t.Fatal("nil client accepted")
	}
	l, err := New(NewMemoryStore(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if l.cfg.FreezeWindow != time.Minute || l.cfg.FreezeLevelTTL != 24*time.Hour || fmt.Sprint(l.cfg.FreezeTTLs) != "[15s 30s 1m0s 5m0s]" {
		t.Fatal("policy defaults")
	}
}

func TestComponentSlide(t *testing.T) {
	cfg := Config{SecretKey: testKey, FreezeThreshold: 5}
	store := NewMemoryStore()
	if _, err := NewSlideService(store, cfg, nil); err == nil {
		t.Fatal("no backgrounds")
	}
	s, err := NewSlideService(store, cfg, []image.Image{image.NewRGBA(image.Rect(0, 0, 360, 210))}, slide.WithGenGraphNumber(2))
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Issue(context.Background(), IssueRequest{ClientKey: "session-slide", Signals: testSig("")})
	if err != nil {
		t.Fatal(err)
	}
	if out.ID == "" || out.Public == nil || out.Width != 300 || out.Height != 220 || !strings.HasPrefix(out.Master, "data:image/jpeg") || !strings.HasPrefix(out.Tile, "data:image/png") {
		t.Fatal("bad public response")
	}
	wire, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err = json.Unmarshal(wire, &body); err != nil {
		t.Fatal(err)
	}
	var public map[string]json.RawMessage
	if err = json.Unmarshal(body["public"], &public); err != nil {
		t.Fatal(err)
	}
	if public["x"] != nil || public["y"] != nil || body["answer"] != nil || body["risk_level"] != nil {
		t.Fatal("private data in issue response")
	}
}

func TestComponentFailure(t *testing.T) {
	for _, tc := range []struct {
		err          error
		code         string
		retry, count bool
	}{
		{nil, "", false, false}, {ErrNotFound, CodeNotFound, true, false}, {ErrStore, CodeInternal, false, false},
		{ErrRateLimited, CodeRateLimited, true, false}, {ErrPoWInvalid, CodePoWInvalid, true, false},
		{&LockedError{RetryAfterMs: 5}, CodeLocked, true, false}, {ErrBadAnswer, CodeBadGeometry, true, true},
		{fmt.Errorf("wrapped: %w", &BadAnswerError{RetryAfterMs: 15000}), CodeLocked, true, true},
	} {
		got := ClassifyFailure(tc.err)
		if got.Code != tc.code || got.Retryable != tc.retry || got.CountFailure != tc.count || got.RetryAfterMs != RetryAfterMs(tc.err) {
			t.Fatal(got)
		}
	}
}

func TestMemoryPolicy(t *testing.T) {
	store := NewMemoryStore()
	checkFreezePolicy(t, store, store)
}

func TestRedisMixedV8V9Policy(t *testing.T) {
	v9 := redisStore(t)
	client := redis8.NewClient(&redis8.Options{Addr: os.Getenv("REDIS_ADDR")})
	defer client.Close()
	v8 := NewRedisStoreV8(client)
	checkFreezePolicy(t, v8, v9)
	checkFreezePolicy(t, v9, v8)
	if addr := os.Getenv("REDIS_SENTINEL_ADDR"); addr != "" {
		t.Run("sentinel", func(t *testing.T) {
			failover := redis8.NewFailoverClient(&redis8.FailoverOptions{MasterName: "captcha-test", SentinelAddrs: []string{addr}})
			defer failover.Close()
			checkFreezePolicy(t, NewRedisStoreV8(failover), v9)
		})
	}
}

func checkFreezePolicy(t *testing.T, a, b GeometryStore) {
	t.Helper()
	ctx := context.Background()
	const client = "component-session"
	cfg := Config{SecretKey: testKey, KeyPrefix: fmt.Sprintf("test:%d:", time.Now().UnixNano()),
		FreezeThreshold: 5, MinSolveTime: time.Millisecond, PoWBaseDifficulty: 3, PoWMaxDifficulty: 5,
		PoWProbeProb: -1, PoWJitterBits: -1, AllowNonBrowser: true, AllowMissingPiecePress: true,
		DisableSessionWarmup: true, IssueRateMax: 200, VerifyRateMax: 200}
	clk := &fakeClock{t: time.Now()}
	newReplica := func(store GeometryStore) *Layer {
		l, err := New(store, cfg)
		if err != nil {
			t.Fatal(err)
		}
		l.now = clk.now
		return l
	}
	first, second := newReplica(a), newReplica(b)
	_, ip, err := first.requireIPHash(testSig(""))
	if err != nil {
		t.Fatal(err)
	}
	countKey, levelKey := first.freezeKeys(ip)
	checkValue := func(k, want string) {
		t.Helper()
		raw, err := a.Get(ctx, k)
		if want == "" && errors.Is(err, ErrNotFound) {
			return
		}
		if err != nil || string(raw) != want {
			t.Fatalf("%s got %q err=%v want %q", k, raw, err, want)
		}
	}
	wrong := mustJSON(SlideSubmit{X: 1, Y: 1})
	attempt := func(want int64) {
		t.Helper()
		iss := issueSlide(t, first, clk, client)
		_, err := verifyOK(t, second, iss, client, wrong, humanTrajectory())
		f := ClassifyFailure(err)
		if !errors.Is(err, ErrBadAnswer) || !f.CountFailure || f.RetryAfterMs != want {
			t.Fatalf("wrong answer: %v want %d", err, want)
		}
	}
	for i := 0; i < 5; i++ {
		attempt(0)
	}
	checkValue(countKey, "5")
	checkValue(first.globalBadKey(), "5")
	checkValue(first.epochKey(ip), "5")
	checkValue(first.freezeKey(ip), "")
	checkValue(first.bindLockKey(hashClient(client), ip), "")
	// Only one replica may consume the sixth challenge.
	iss := issueSlide(t, first, clk, client)
	req := VerifyRequest{ID: iss.ID, Answer: wrong, Trajectory: humanTrajectory(), ClientKey: client, Signals: testSig(""), PoWNonce: powNonce(t, iss)}
	var wg sync.WaitGroup
	var counted int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(l *Layer) {
			defer wg.Done()
			_, err := l.Verify(ctx, req)
			if err == nil {
				t.Error("wrong answer passed")
			}
			if f := ClassifyFailure(err); f.CountFailure {
				atomic.AddInt32(&counted, 1)
				if f.Code != CodeLocked || f.RetryAfterMs != 15000 {
					t.Error(f)
				}
			}
		}([]*Layer{first, second}[i%2])
	}
	wg.Wait()
	if counted != 1 {
		t.Fatalf("counted %d", counted)
	}
	checkValue(first.globalBadKey(), "6")
	checkValue(first.epochKey(ip), "6")
	checkValue(countKey, "")
	checkValue(levelKey, "1")
	clk.advance(time.Second)
	_, err = second.Issue(ctx, IssueRequest{ClientKey: client, Signals: testSig("")})
	if !errors.Is(err, ErrLocked) || RetryAfterMs(err) != 14000 {
		t.Fatalf("lock did not count down: %v", err)
	}
	// Simulate expiry so the test need not wait through the production schedule.
	expire := func() {
		for _, k := range []string{first.freezeKey(ip), first.bindLockKey(hashClient(client), ip)} {
			if err := a.Delete(ctx, k); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, delay := range []int64{30000, 60000, 300000, 300000} {
		expire()
		for i := 0; i < 5; i++ {
			attempt(0)
		}
		attempt(delay)
	}
	expire()
	attempt(0)
	// An aborted claim must not clear the history.
	claimID := issueSlide(t, first, clk, client).ID
	claim, err := second.ClaimGeometry(ctx, claimID, hashClient(client), ip)
	if err != nil {
		t.Fatal(err)
	}
	if err = second.FinalizeAbort(ctx, ip, claim.ClaimToken); err != nil {
		t.Fatal(err)
	}
	if err = first.FinalizeSuccess(ctx, ip, claim.ClaimToken); err == nil {
		t.Fatal("stale reset")
	}
	checkValue(countKey, "1")
	checkValue(levelKey, "5")
	iss = issueSlide(t, first, clk, client)
	if _, err = verifyOK(t, second, iss, client, mustJSON(SlideSubmit{X: 120, Y: 80}), humanTrajectory()); err != nil {
		t.Fatal(err)
	}
	checkValue(countKey, "")
	checkValue(levelKey, "")
	checkValue(first.epochKey(ip), "31")
	for i := 0; i < 5; i++ {
		attempt(0)
	}
	attempt(15000)
}

func TestPolicyExpiry(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkExpiry(t, NewMemoryStore()) })
	t.Run("redis", func(t *testing.T) { checkExpiry(t, redisStore(t)) })
}

func checkExpiry(t *testing.T, store GeometryStore) {
	t.Helper()
	ctx := context.Background()
	const client = "expiry-test"
	l, err := New(store, Config{SecretKey: testKey, KeyPrefix: fmt.Sprintf("expire:%d:", time.Now().UnixNano()),
		FreezeWindow: 300 * time.Millisecond, FreezeThreshold: 1, FreezeLevelTTL: time.Hour, FreezeTTLs: []time.Duration{150 * time.Millisecond, 500 * time.Millisecond},
		MinSolveTime: time.Millisecond, AllowNonBrowser: true, AllowMissingPiecePress: true, DisableSessionWarmup: true,
		PoWProbeProb: -1, PoWJitterBits: -1, PoWBaseDifficulty: 3, PoWMaxDifficulty: 5})
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Now()}
	l.now = clk.now
	attempt := func(delay int64) {
		t.Helper()
		iss := issueSlide(t, l, clk, client)
		_, err := verifyOK(t, l, iss, client, mustJSON(SlideSubmit{X: 1, Y: 1}), humanTrajectory())
		if !errors.Is(err, ErrBadAnswer) || RetryAfterMs(err) != delay {
			t.Fatalf("expected %d ms, got %v", delay, err)
		}
	}
	attempt(0)
	time.Sleep(350 * time.Millisecond)
	attempt(0)
	attempt(150)
	if err := l.PreflightIssue(ctx, client, testSig("")); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	time.Sleep(210 * time.Millisecond)
	attempt(0)
	attempt(500)
}

func TestRateLimitDelay(t *testing.T) {
	l, clk := newLayer(t, Config{IssueRateMax: 1})
	issueSlide(t, l, clk, "rate-limit-session")
	f := ClassifyFailure(l.PreflightIssue(context.Background(), "rate-limit-session", testSig("")))
	if f.Code != CodeRateLimited || f.RetryAfterMs <= 0 || f.RetryAfterMs > 60000 || f.CountFailure {
		t.Fatal(f)
	}
}

func TestUnavailableV8Store(t *testing.T) {
	client := redis8.NewClient(&redis8.Options{Addr: "127.0.0.1:1"})
	client.Close()
	l, err := New(NewRedisStoreV8(client), Config{SecretKey: testKey, FreezeThreshold: 5})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.PreflightIssue(context.Background(), "session", testSig("")); !errors.Is(err, ErrStore) {
		t.Fatal(err)
	}
}

func TestStrictVerification(t *testing.T) {
	ctx := context.Background()
	cfg := Config{SecretKey: testKey, ForceStrict: true, HardRejectScore: 0.3, FreezeThreshold: 5, PoWProbeProb: -1, DisableSessionWarmup: true}
	l, err := New(NewMemoryStore(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Now()}
	l.now = clk.now
	iss := issueSlide(t, l, clk, "strict-session")
	browser := BrowserSignals{Languages: []string{"en", "fr"}, Platform: "MacIntel", HardwareConcurrency: 8}
	browser.JSChallengeResponse = jsResponse(iss, browser)
	req := VerifyRequest{ID: iss.ID, ClientKey: "strict-session", Signals: testSig(""), Browser: browser,
		Answer: mustJSON(SlideSubmit{X: 120, Y: 80}), PoWNonce: powNonce(t, iss)}
	if _, err = l.Verify(ctx, req); !errors.Is(err, ErrPiecePressRequired) {
		t.Fatalf("no press: %v", err)
	}
	req.Trajectory = humanTrajectory()
	req.Trajectory.Events[2] = "pointercancel"
	if _, err = l.Verify(ctx, req); !errors.Is(err, ErrBadTrajectory) {
		t.Fatalf("cancelled: %v", err)
	}
	req.Trajectory = humanTrajectory()
	req.Trajectory.Points[4].T = 0
	if _, err = l.Verify(ctx, req); !errors.Is(err, ErrBadTrajectory) {
		t.Fatalf("invalid time: %v", err)
	}
	req.Trajectory = humanTrajectory()
	if _, err = l.Verify(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Verify(ctx, req); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reused: %v", err)
	}
}

func TestClientContract(t *testing.T) {
	var req VerifyRequest
	if err := json.Unmarshal([]byte(`{"id":"test","answer":{"x":1,"y":2},"pow_nonce":"abc","clientKey":"test","signals":{"ip":"192.0.2.1"}}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.PoWNonce != "abc" || req.ID != "test" || req.ClientKey != "" || req.Signals.IP != "" {
		t.Fatal("invalid verify binding")
	}
	b, err := json.Marshal(ClassifyFailure(&BadAnswerError{RetryAfterMs: 15000}))
	if err != nil || !strings.Contains(string(b), `"error_code":"locked"`) || !strings.Contains(string(b), `"retry_after_ms":15000`) {
		t.Fatal(string(b), err)
	}
}
