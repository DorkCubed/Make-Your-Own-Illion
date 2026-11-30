package admin

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/site"
)

func TestAuth(t *testing.T) {
	cfg, password, err := site.NewAdmin()
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	secret := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret:" + r.URL.Path)) })
	mux := http.NewServeMux()
	mux.Handle(a.Prefix()+"/", a.Handler(secret))
	mux.Handle(a.Prefix(), a.Handler(secret))
	ts := httptest.NewServer(mux)
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	get := func(path string) (int, string) {
		resp, err := c.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := new(strings.Builder)
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return resp.StatusCode, b.String()
	}
	login := func(pw string) int {
		resp, err := c.PostForm(ts.URL+a.Prefix()+"/login", url.Values{"password": {pw}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if _, body := get(a.Prefix() + "/"); !strings.Contains(body, `name="password"`) {
		t.Fatal("signed-out visitors should see the login form")
	}
	if code, _ := get(a.Prefix() + "/api/overview"); code != http.StatusUnauthorized {
		t.Fatalf("API while signed out = %d", code)
	}
	if code := login("wrong"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d", code)
	}
	login(password)
	if _, body := get(a.Prefix() + "/api/overview"); body != "secret:/api/overview" {
		t.Fatalf("after login: %q", body)
	}

	// A forged cookie doesn't work.
	jar2, _ := cookiejar.New(nil)
	u, _ := url.Parse(ts.URL + a.Prefix() + "/")
	jar2.SetCookies(u, []*http.Cookie{{Name: cookieName, Value: "9999999999.deadbeef"}})
	c2 := &http.Client{Jar: jar2}
	resp, _ := c2.Get(ts.URL + a.Prefix() + "/api/x")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged cookie = %d", resp.StatusCode)
	}

	// Brute force gets throttled, even with the right password afterwards.
	for i := 0; i < maxFailures; i++ {
		login("nope")
	}
	if code := login(password); code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures = %d, want 429", maxFailures, code)
	}
}
