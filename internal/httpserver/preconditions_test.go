package httpserver_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

type conditionalEndpoint struct {
	name      string
	path      string
	rangeable bool
}

func startConditionalEndpointServer(t *testing.T) (*httptest.Server, []conditionalEndpoint) {
	t.Helper()
	dir := t.TempDir()
	writeBook(t, dir, "conditional.epub", epubtest.Book{
		Title:      "Conditional Endpoints",
		Creators:   []string{"Writer"},
		Identifier: "urn:isbn:conditional",
		Covers: []epubtest.CoverSpec{{
			Body:      coverImage(t, "png", 40, 60),
			Path:      "cover.png",
			MediaType: "image/png",
		}},
	})
	ts, lib := startServer(t, dir)
	book := lib.List()[0]
	id := url.PathEscape(book.ID)
	return ts, []conditionalEndpoint{
		{name: "catalog", path: "/opds/books"},
		{name: "download", path: "/books/" + id + "/download", rangeable: true},
		{name: "cover", path: "/books/" + id + "/cover", rangeable: true},
		{name: "thumbnail", path: "/books/" + id + "/thumbnail", rangeable: true},
	}
}

func requestHeaderValues(t *testing.T, client *http.Client, method, target string, headers map[string][]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func TestConditionalEndpointsUseStrictEntityTagPreconditions(t *testing.T) {
	ts, endpoints := startConditionalEndpointServer(t)
	client := ts.Client()

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			target := ts.URL + ep.path
			base, _ := request(t, client, http.MethodGet, target, nil)
			if base.StatusCode != http.StatusOK {
				t.Fatalf("baseline status = %d", base.StatusCode)
			}
			tag := base.Header.Get("ETag")
			if tag == "" || strings.HasPrefix(tag, "W/") || !strings.HasPrefix(tag, `"`) || !strings.HasSuffix(tag, `"`) {
				t.Fatalf("ETag = %q, want a strong entity tag", tag)
			}
			if got := base.Header.Get("Cache-Control"); got != "private, no-cache" {
				t.Fatalf("baseline Cache-Control = %q, want private, no-cache", got)
			}

			weak := "W/" + tag
			cases := []struct {
				name    string
				headers map[string][]string
				want    int
			}{
				{"If-Match current tag", map[string][]string{"If-Match": {tag}}, http.StatusOK},
				{"If-Match lone wildcard", map[string][]string{"If-Match": {"*"}}, http.StatusOK},
				{"If-Match wildcard with whitespace", map[string][]string{"If-Match": {"  *  "}}, http.StatusOK},
				{"If-Match current after quoted comma", map[string][]string{"If-Match": {`"a,b", ` + tag}}, http.StatusOK},
				{"If-Match list containing current", map[string][]string{"If-Match": {`"other", ` + tag}}, http.StatusOK},
				{"If-Match weak tag fails strong comparison", map[string][]string{"If-Match": {weak}}, http.StatusPreconditionFailed},
				{"If-Match stale tag", map[string][]string{"If-Match": {`"stale"`}}, http.StatusPreconditionFailed},
				{"If-Match failure precedes matching If-None-Match", map[string][]string{"If-Match": {`"stale"`}, "If-None-Match": {tag}}, http.StatusPreconditionFailed},
				{"If-Match current then matching If-None-Match", map[string][]string{"If-Match": {tag}, "If-None-Match": {tag}}, http.StatusNotModified},
				{"If-Match wildcard then matching If-None-Match", map[string][]string{"If-Match": {"*"}, "If-None-Match": {tag}}, http.StatusNotModified},
				{"malformed If-Match tag suffix", map[string][]string{"If-Match": {tag + "garbage"}}, http.StatusPreconditionFailed},
				{"malformed If-Match wildcard suffix", map[string][]string{"If-Match": {"*garbage"}}, http.StatusPreconditionFailed},
				{"malformed If-Match adjacent tags", map[string][]string{"If-Match": {tag + tag}}, http.StatusPreconditionFailed},
				{"malformed If-Match mixed wildcard", map[string][]string{"If-Match": {"*, " + tag}}, http.StatusPreconditionFailed},
				{"malformed If-Match lowercase weak prefix", map[string][]string{"If-Match": {"w/" + tag}}, http.StatusPreconditionFailed},
				{"If-None-Match current tag", map[string][]string{"If-None-Match": {tag}}, http.StatusNotModified},
				{"If-None-Match weak current tag", map[string][]string{"If-None-Match": {weak}}, http.StatusNotModified},
				{"If-None-Match list containing current", map[string][]string{"If-None-Match": {`"other", ` + tag}}, http.StatusNotModified},
				{"If-None-Match current after quoted comma", map[string][]string{"If-None-Match": {`"a,b", ` + tag}}, http.StatusNotModified},
				{"If-None-Match lone wildcard", map[string][]string{"If-None-Match": {"*"}}, http.StatusNotModified},
				{"If-None-Match tolerates empty list elements", map[string][]string{"If-None-Match": {`, , "other", ` + tag + " ,"}}, http.StatusNotModified},
				{"If-None-Match stale tag", map[string][]string{"If-None-Match": {`"stale"`}}, http.StatusOK},
				{"malformed If-None-Match tag suffix", map[string][]string{"If-None-Match": {tag + "garbage"}}, http.StatusOK},
				{"malformed If-None-Match wildcard suffix", map[string][]string{"If-None-Match": {"*garbage"}}, http.StatusOK},
				{"malformed If-None-Match adjacent tags", map[string][]string{"If-None-Match": {tag + tag}}, http.StatusOK},
				{"malformed If-None-Match mixed wildcard", map[string][]string{"If-None-Match": {"*, " + tag}}, http.StatusOK},
				{"malformed If-None-Match lowercase weak prefix", map[string][]string{"If-None-Match": {"w/" + tag}}, http.StatusOK},
				{"multi-line If-None-Match second line matches", map[string][]string{"If-None-Match": {`"other"`, tag}}, http.StatusNotModified},
				{"multi-line If-None-Match second line malformed", map[string][]string{"If-None-Match": {tag, "garbage"}}, http.StatusOK},
				{"multi-line If-Match second line matches", map[string][]string{"If-Match": {`"other"`, tag}}, http.StatusOK},
				{"multi-line If-Match wildcard mixed with tag", map[string][]string{"If-Match": {"*", tag}}, http.StatusPreconditionFailed},
				{"multi-line If-Match second line malformed", map[string][]string{"If-Match": {tag, "garbage"}}, http.StatusPreconditionFailed},
				{"whitespace If-Match is ignored", map[string][]string{"If-Match": {"   "}}, http.StatusOK},
				{"whitespace If-None-Match is ignored", map[string][]string{"If-None-Match": {"   "}}, http.StatusOK},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					resp, body := requestHeaderValues(t, client, http.MethodGet, target, tc.headers)
					if resp.StatusCode != tc.want {
						t.Fatalf("status = %d, want %d; body = %q", resp.StatusCode, tc.want, body)
					}
					if got := resp.Header.Get("ETag"); got != tag {
						t.Fatalf("ETag = %q, want %q", got, tag)
					}
					if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
						t.Fatalf("Cache-Control = %q, want private, no-cache", got)
					}
					if ep.name == "download" && resp.Header.Get("Last-Modified") != "" {
						t.Fatalf("Last-Modified = %q, want omitted", resp.Header.Get("Last-Modified"))
					}
					switch tc.want {
					case http.StatusNotModified:
						if len(body) != 0 {
							t.Fatalf("304 body = %q, want empty", body)
						}
					case http.StatusOK:
						if len(body) == 0 {
							t.Fatal("200 body is empty")
						}
					case http.StatusPreconditionFailed:
						if !strings.Contains(string(body), "precondition failed") {
							t.Fatalf("412 body = %q", body)
						}
					}
				})
			}

			resp, body := requestHeaderValues(t, client, http.MethodHead, target, map[string][]string{"If-None-Match": {tag}})
			if resp.StatusCode != http.StatusNotModified || len(body) != 0 || resp.Header.Get("ETag") != tag || resp.Header.Get("Cache-Control") != "private, no-cache" {
				t.Fatalf("conditional HEAD = %d, body %d, headers %v", resp.StatusCode, len(body), resp.Header)
			}
		})
	}
}

func TestConditionalContentPreservesRangeAndIfRange(t *testing.T) {
	ts, endpoints := startConditionalEndpointServer(t)
	client := ts.Client()

	for _, ep := range endpoints {
		if !ep.rangeable {
			continue
		}
		t.Run(ep.name, func(t *testing.T) {
			target := ts.URL + ep.path
			base, full := request(t, client, http.MethodGet, target, nil)
			if base.StatusCode != http.StatusOK || len(full) < 20 {
				t.Fatalf("baseline = %d with %d bytes", base.StatusCode, len(full))
			}
			tag := base.Header.Get("ETag")
			contentRange := fmt.Sprintf("bytes 0-9/%d", len(full))
			dateValidator := time.Now().UTC().Format(http.TimeFormat)
			cases := []struct {
				name             string
				headers          map[string][]string
				want             int
				wantBody         []byte
				wantContentRange string
			}{
				{
					name:             "Range",
					headers:          map[string][]string{"Range": {"bytes=0-9"}},
					want:             http.StatusPartialContent,
					wantBody:         full[:10],
					wantContentRange: contentRange,
				},
				{
					name:             "Range with matching If-Range",
					headers:          map[string][]string{"Range": {"bytes=0-9"}, "If-Range": {tag}},
					want:             http.StatusPartialContent,
					wantBody:         full[:10],
					wantContentRange: contentRange,
				},
				{
					name:     "Range with stale If-Range",
					headers:  map[string][]string{"Range": {"bytes=0-9"}, "If-Range": {`"stale"`}},
					want:     http.StatusOK,
					wantBody: full,
				},
				{
					name:     "Range with weak If-Range",
					headers:  map[string][]string{"Range": {"bytes=0-9"}, "If-Range": {"W/" + tag}},
					want:     http.StatusOK,
					wantBody: full,
				},
				{
					name:     "Range with date If-Range",
					headers:  map[string][]string{"Range": {"bytes=0-9"}, "If-Range": {dateValidator}},
					want:     http.StatusOK,
					wantBody: full,
				},
				{
					name:             "Range with future If-Modified-Since",
					headers:          map[string][]string{"Range": {"bytes=0-9"}, "If-Modified-Since": {dateValidator}},
					want:             http.StatusPartialContent,
					wantBody:         full[:10],
					wantContentRange: contentRange,
				},
				{
					name:     "Range with matching If-None-Match",
					headers:  map[string][]string{"Range": {"bytes=0-9"}, "If-None-Match": {tag}},
					want:     http.StatusNotModified,
					wantBody: nil,
				},
				{
					name:             "Range with matching If-Match",
					headers:          map[string][]string{"Range": {"bytes=0-9"}, "If-Match": {tag}},
					want:             http.StatusPartialContent,
					wantBody:         full[:10],
					wantContentRange: contentRange,
				},
				{
					name:     "Range with failing If-Match",
					headers:  map[string][]string{"Range": {"bytes=0-9"}, "If-Match": {`"stale"`}},
					want:     http.StatusPreconditionFailed,
					wantBody: []byte("precondition failed\n"),
				},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					resp, body := requestHeaderValues(t, client, http.MethodGet, target, tc.headers)
					if resp.StatusCode != tc.want {
						t.Fatalf("status = %d, want %d; body = %q", resp.StatusCode, tc.want, body)
					}
					if !bytes.Equal(body, tc.wantBody) {
						t.Fatalf("body = %q, want %q", body, tc.wantBody)
					}
					if got := resp.Header.Get("Content-Range"); got != tc.wantContentRange {
						t.Fatalf("Content-Range = %q, want %q", got, tc.wantContentRange)
					}
					if got := resp.Header.Get("ETag"); got != tag {
						t.Fatalf("ETag = %q, want %q", got, tag)
					}
					if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
						t.Fatalf("Cache-Control = %q, want private, no-cache", got)
					}
					if ep.name == "download" && resp.Header.Get("Last-Modified") != "" {
						t.Fatalf("Last-Modified = %q, want omitted", resp.Header.Get("Last-Modified"))
					}
				})
			}
		})
	}
}
