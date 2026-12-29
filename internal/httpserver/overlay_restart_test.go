package httpserver_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func TestCatalogETagStableAcrossWarmOverlayRestart(t *testing.T) {
	dir, state, cache := t.TempDir(), t.TempDir(), t.TempDir()
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Book", Creators: []string{"Author"}})
	cfg := filepath.Join(state, "config.json")
	write := func(name, data string) {
		t.Helper()
		tmp := filepath.Join(state, name+".new")
		if err := os.WriteFile(tmp, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(state, name)); err != nil {
			t.Fatal(err)
		}
	}
	const header = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
	row := func(genre string) string {
		return "book.epub,fiction," + genre + ",novel,50000,novel,200,220,2000,,,OLW,curated\n"
	}
	write("config.json", `{"libraryCSV":"table.csv"}`)
	write("table.csv", header+row("fantasy"))

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var nanos atomic.Int64
	nanos.Store(t0.UnixNano())
	clock := func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	raw, err := library.Open(dir, library.WithCacheDir(cache), library.WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	start := func() (*library.Live, context.CancelFunc, chan error) {
		live := library.NewLive()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- live.Run(ctx, dir, 100*time.Millisecond, io.Discard,
				library.WithCacheDir(cache), library.WithConfigFile(cfg), library.WithClock(clock))
		}()
		return live, cancel, done
	}
	stop := func(ts *httptest.Server, cancel context.CancelFunc, done chan error) {
		t.Helper()
		ts.Close()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	etag := func(ts *httptest.Server) string {
		t.Helper()
		resp, body := request(t, ts.Client(), http.MethodGet, ts.URL+"/opds/genres", nil)
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("GET genres = %d %q", resp.StatusCode, body)
		}
		if tag := resp.Header.Get("ETag"); tag != "" {
			return tag
		}
		t.Fatal("catalog response has no ETag")
		return ""
	}

	live1, cancel1, done1 := start()
	ts1 := httptest.NewServer(httpserver.NewLive(live1))
	eventually(t, func() bool {
		cur := live1.Current()
		return cur != nil && cur.Classified() && len(cur.List()) == 1 && cur.List()[0].Classification.Genres[0] == "fantasy"
	})
	initialTag := etag(ts1)

	t1 := t0.Add(3 * time.Hour)
	nanos.Store(t1.UnixNano())
	write("table.csv", header+row("horror"))
	eventually(t, func() bool {
		cur := live1.Current()
		return cur != nil && cur.CatalogUpdated().Equal(t1) && cur.Classified() &&
			len(cur.List()) == 1 && cur.List()[0].Classification.Genres[0] == "horror"
	})
	editedTag := etag(ts1)
	if editedTag == initialTag {
		t.Fatal("visible classification edit reused the old ETag")
	}
	resp, _ := request(t, ts1.Client(), http.MethodGet, ts1.URL+"/opds/genres", map[string]string{"If-None-Match": editedTag})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET after edit = %d, want 304", resp.StatusCode)
	}
	stop(ts1, cancel1, done1)

	t2 := t1.Add(time.Hour)
	nanos.Store(t2.UnixNano())
	live2, cancel2, done2 := start()
	eventually(t, func() bool {
		cur := live2.Current()
		return cur != nil && cur.Classified() && cur.CatalogUpdated().Equal(t1) &&
			len(cur.List()) == 1 && cur.List()[0].Classification.Genres[0] == "horror"
	})
	ts2 := httptest.NewServer(httpserver.NewLive(live2))
	warmTag := etag(ts2)
	if warmTag != editedTag {
		t.Fatalf("warm restart changed ETag: %q -> %q", editedTag, warmTag)
	}
	resp, _ = request(t, ts2.Client(), http.MethodGet, ts2.URL+"/opds/genres", map[string]string{"If-None-Match": editedTag})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET after restart = %d, want 304", resp.StatusCode)
	}

	t3 := t2.Add(time.Hour)
	nanos.Store(t3.UnixNano())
	write("table.csv", header+row("western"))
	eventually(t, func() bool {
		cur := live2.Current()
		return cur != nil && cur.CatalogUpdated().Equal(t3) && cur.Classified() &&
			len(cur.List()) == 1 && cur.List()[0].Classification.Genres[0] == "western"
	})
	resp, body := request(t, ts2.Client(), http.MethodGet, ts2.URL+"/opds/genres", map[string]string{"If-None-Match": editedTag})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == editedTag || !strings.Contains(string(body), "western") {
		t.Fatalf("GET after later edit = %d, tag=%q, body=%q", resp.StatusCode, resp.Header.Get("ETag"), body)
	}
	stop(ts2, cancel2, done2)
}
