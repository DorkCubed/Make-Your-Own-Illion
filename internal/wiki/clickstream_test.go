package wiki

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func gzipped(t *testing.T, s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func TestClickstream(t *testing.T) {
	dump := gzipped(t, strings.Join([]string{
		"Copa_Libertadores\tSantos_FC\tlink\t500",
		"Copa_Libertadores\tCR_Flamengo\tlink\t900",
		"Copa_Libertadores\tSantos_FC\tother\t50", // not a link click
		"other-search\tSantos_FC\texternal\t99999",
		"Pelé\tSantos_FC\tlink\t7000", // not a context we asked for
	}, "\n")+"\n")

	downloads := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/2026-10/clickstream-enwiki-2026-10.tsv.gz") {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			downloads++
			w.Write(dump)
		}
	}))
	defer srv.Close()

	c := NewClient("", t.TempDir())
	c.DumpsURL = srv.URL
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ { // the second call must come from the cache
		got, err := c.Clickstream(context.Background(), "en.wikipedia", []string{"Copa Libertadores"}, now)
		if err != nil {
			t.Fatal(err)
		}
		m := got["Copa Libertadores"]
		if m["Santos FC"] != 500 || m["CR Flamengo"] != 900 || len(m) != 2 {
			t.Fatalf("clicks = %v", m)
		}
	}
	if downloads != 1 {
		t.Errorf("downloaded the dump %d times, want 1", downloads)
	}
}

func TestSiteID(t *testing.T) {
	for in, want := range map[string]string{"pt.wikipedia": "ptwiki", "en.wikiquote": "enwikiquote", "zh-yue.wikipedia": "zh_yuewiki"} {
		if got := SiteID(in); got != want {
			t.Errorf("SiteID(%q) = %q, want %q", in, got, want)
		}
	}
}
