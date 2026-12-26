package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/noahnghg/WiseXpense/server/internal/service"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

const password = "correct horse battery"

type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	ip     string
	header map[string]string
}

func (c *client) do(method, path, body string) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.ip != "" {
		r.RemoteAddr = c.ip + ":1234"
	}
	for k, v := range c.header {
		r.Header.Set(k, v)
	}
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		c.cookie = ck
	}
	return w
}

func (c *client) want(status int, method, path, body string) string {
	c.t.Helper()
	w := c.do(method, path, body)
	if w.Code != status {
		c.t.Fatalf("%s %s = %d %s; want %d", method, path, w.Code, w.Body, status)
	}
	return w.Body.String()
}

func newServer(t *testing.T, st *store.Store, pw string) *Server {
	t.Helper()
	svc, err := service.New(context.Background(), st, nil, service.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DoSync(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	s, err := New(svc, st, Config{Password: pw, Files: fstest.MapFS{
		"app.html":              {Data: []byte(`<script>hello()</script><script src="/x.js"></script>`)},
		"_next/static/chunk.js": {Data: []byte(strings.Repeat("a", 500))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func setup(t *testing.T) (*Server, *client) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := newServer(t, st, password)
	return s, &client{t: t, h: s.Handler()}
}

func loginBody(pw, code string) string {
	b, _ := json.Marshal(credentials{pw, code})
	return string(b)
}

func TestEverythingPrivateNeedsASession(t *testing.T) {
	_, c := setup(t)
	for _, e := range []string{
		"POST /api/logout", "POST /api/logout-all", "POST /api/two-factor/setup", "POST /api/two-factor/enable",
		"POST /api/two-factor/disable", "GET /api/overview", "GET /api/transactions", "GET /api/insights",
		"GET /api/recurring", "GET /api/export.csv", "POST /api/ask", "POST /api/sync", "POST /api/connect",
		"POST /api/category", "PUT /api/budgets", "POST /api/goals", "PUT /api/goals/1", "DELETE /api/goals/1",
	} {
		method, path, _ := strings.Cut(e, " ")
		c.want(401, method, path, "")
	}
	c.cookie = &http.Cookie{Name: "__Host-wisexpense", Value: "forged"}
	c.want(401, "GET", "/api/overview", "")
}

func TestShortPasswordRefused(t *testing.T) {
	for _, pw := range []string{"", "short"} {
		if _, err := New(nil, nil, Config{Password: pw}); err == nil {
			t.Errorf("password %q was accepted", pw)
		}
	}
}

func TestLoginAndLogout(t *testing.T) {
	_, c := setup(t)
	c.want(401, "POST", "/api/login", loginBody("wrong password!", ""))
	c.want(200, "POST", "/api/login", loginBody(password, ""))
	if ck := c.cookie; !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Name != "__Host-wisexpense" {
		t.Errorf("weak cookie: %+v", ck)
	}
	c.want(200, "GET", "/api/overview", "")
	old := *c.cookie
	c.want(200, "POST", "/api/logout", "")
	c.cookie = &old
	c.want(401, "GET", "/api/overview", "") // the old cookie is dead on the server too
}

func TestLoginRateLimitIsPerAddress(t *testing.T) {
	s, c := setup(t)
	c.ip = "203.0.113.9"
	for range maxFailures {
		c.want(401, "POST", "/api/login", loginBody("wrong password!", ""))
	}
	c.want(429, "POST", "/api/login", loginBody(password, ""))

	// Without a configured proxy header, a claimed address is ignored.
	c.header = map[string]string{"Fly-Client-IP": "198.51.100.1", "X-Forwarded-For": "198.51.100.1"}
	c.want(429, "POST", "/api/login", loginBody(password, ""))

	other := &client{t: t, h: c.h, ip: "198.51.100.7"}
	other.want(200, "POST", "/api/login", loginBody(password, ""))

	s.auth.now = func() time.Time { return time.Now().Add(failureWindow + time.Minute) }
	c.want(200, "POST", "/api/login", loginBody(password, ""))
}

func TestCrossSiteRequestsRefused(t *testing.T) {
	_, c := setup(t)
	c.want(200, "POST", "/api/login", loginBody(password, ""))
	c.header = map[string]string{"Sec-Fetch-Site": "cross-site"}
	c.want(403, "POST", "/api/goals", `{"name":"x","target":1}`)
	c.header = map[string]string{"Content-Type": "text/plain"}
	c.want(415, "POST", "/api/goals", `{"name":"x","target":1}`)
}

func TestSessionsExpireAndDieWithThePassword(t *testing.T) {
	s, c := setup(t)
	c.want(200, "POST", "/api/login", loginBody(password, ""))

	changed := &client{t: t, h: newServer(t, s.store, "a different password").Handler(), cookie: c.cookie}
	changed.want(401, "GET", "/api/overview", "")
	c.want(200, "GET", "/api/overview", "")

	s.auth.now = func() time.Time { return time.Now().Add(sessionIdle) }
	c.want(401, "GET", "/api/overview", "")
}

func TestTOTPVectors(t *testing.T) { // RFC 6238 appendix B, last six digits
	key := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if got := totpCode(key, unix/totpPeriod); got != want {
			t.Errorf("code at %d = %s; want %s", unix, got, want)
		}
	}
}

func TestTwoFactor(t *testing.T) {
	s, c := setup(t)
	now := time.Now()
	s.auth.now = func() time.Time { return now }
	c.want(200, "POST", "/api/login", loginBody(password, ""))

	var setup struct{ Secret string }
	json.Unmarshal([]byte(c.want(200, "POST", "/api/two-factor/setup", "")), &setup)
	code := func() string {
		key, _ := b32.DecodeString(setup.Secret)
		return totpCode(key, now.Unix()/totpPeriod)
	}
	c.want(401, "POST", "/api/two-factor/enable", loginBody("wrong password!", code()))
	c.want(200, "POST", "/api/two-factor/enable", loginBody(password, code()))
	c.want(409, "POST", "/api/two-factor/setup", "")

	phone := &client{t: t, h: c.h}
	if body := phone.want(401, "POST", "/api/login", loginBody(password, "")); !strings.Contains(body, "code_required") {
		t.Errorf("body = %s", body)
	}
	phone.want(401, "POST", "/api/login", loginBody(password, code())) // already used to enable
	now = now.Add(time.Minute)
	phone.want(200, "POST", "/api/login", loginBody(password, code()))
	phone.want(401, "POST", "/api/login", loginBody(password, code())) // no replay
	c.want(401, "POST", "/api/two-factor/disable", loginBody(password, ""))
	now = now.Add(time.Minute)
	c.want(200, "POST", "/api/two-factor/disable", loginBody(password, code()))
	(&client{t: t, h: c.h}).want(200, "POST", "/api/login", loginBody(password, ""))
}

func TestBudgetsGoalsAndTransactions(t *testing.T) {
	_, c := setup(t)
	c.want(200, "POST", "/api/login", loginBody(password, ""))
	c.want(400, "PUT", "/api/budgets", `{"category":"Income","cap":100}`)
	c.want(400, "PUT", "/api/budgets", `{"category":"Dining","cap":-5}`)
	c.want(200, "PUT", "/api/budgets", `{"category":"dining","cap":22000}`)
	c.want(400, "POST", "/api/goals", `{"name":" ","target":100}`)
	c.want(200, "POST", "/api/goals", `{"name":"Trip","target":300000,"saved":5000,"target_date":"2027-04-01"}`)
	c.want(200, "POST", "/api/goals", `{"name":"Emergency","target":500000,"account_id":"demo-savings"}`)

	var ov struct {
		Budgets []budgetJSON
		Goals   []goalJSON
		Months  []monthJSON
	}
	json.Unmarshal([]byte(c.want(200, "GET", "/api/overview", "")), &ov)
	if len(ov.Budgets) != 1 || ov.Budgets[0].Category != "Dining" || len(ov.Months) != 6 {
		t.Errorf("overview = %+v", ov)
	}
	if len(ov.Goals) != 2 || ov.Goals[0].Saved != 5000 || ov.Goals[1].Saved != 439000 {
		t.Errorf("goals = %+v; the second should follow its account", ov.Goals)
	}
	c.want(200, "PUT", "/api/goals/1", `{"name":"Japan","target":300000}`)
	c.want(404, "PUT", "/api/goals/99", `{"name":"Japan","target":300000}`)
	c.want(200, "DELETE", "/api/goals/1", "")
	c.want(200, "PUT", "/api/budgets", `{"category":"Dining","cap":0}`)

	var page struct {
		Transactions []struct{ Merchant, Category string }
		More         bool
	}
	json.Unmarshal([]byte(c.want(200, "GET", "/api/transactions", "")), &page)
	if len(page.Transactions) != pageSize || !page.More {
		t.Errorf("first page has %d rows, more=%v", len(page.Transactions), page.More)
	}
	json.Unmarshal([]byte(c.want(200, "GET", "/api/transactions?q=casa+LUPE", "")), &page)
	if len(page.Transactions) == 0 {
		t.Fatal("search found nothing")
	}
	for _, x := range page.Transactions {
		if !strings.Contains(strings.ToLower(x.Merchant), "casa lupe") {
			t.Errorf("search returned %q", x.Merchant)
		}
	}
	c.want(200, "POST", "/api/category", `{"merchant":"`+page.Transactions[0].Merchant+`","category":"Dining"}`)
	c.want(200, "GET", "/api/insights", "")
	c.want(200, "GET", "/api/recurring", "")
	c.want(409, "POST", "/api/ask", `{"question":"hi"}`) // no API key
	c.want(400, "POST", "/api/connect", `{"setup_token":"aHR0cDovL2xvY2FsaG9zdC8="}`)
	if csv := c.want(200, "GET", "/api/export.csv", ""); strings.Count(csv, "\n") < 100 {
		t.Errorf("export is too short: %s", csv)
	}
}

func TestStatic(t *testing.T) {
	_, c := setup(t)
	w := c.do("GET", "/app", "")
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(csp, "'sha256-") || strings.Contains(strings.Split(csp, "style-src")[0], "unsafe") {
		t.Errorf("app page: %d, csp %q", w.Code, csp)
	}
	if loc := c.do("GET", "/", "").Header().Get("Location"); loc != "/app" {
		t.Errorf("/ redirects to %q", loc)
	}
	c.want(404, "GET", "/nope", "")
	c.want(404, "GET", "/api/nope", "")
	c.want(200, "GET", "/healthz", "")
	c.header = map[string]string{"Accept-Encoding": "gzip"}
	if w := c.do("GET", "/_next/static/chunk.js", ""); w.Header().Get("Content-Encoding") != "gzip" {
		t.Error("static file was not compressed")
	}
}

func TestCSVTextDefusesFormulas(t *testing.T) {
	if got := csvText("=HYPERLINK(1)"); got != "'=HYPERLINK(1)" {
		t.Error(got)
	}
	if got := decimal(-5); got != "-0.05" {
		t.Error(got)
	}
}
