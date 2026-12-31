// Copyright 2026 Simone Vellei
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package webui

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	ticket "github.com/henomis/shortribs"
)

const evil = `<script>alert("x")</script>`

func newStore(t *testing.T) *ticket.Store {
	t.Helper()

	s, err := ticket.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { s.Close() })

	return s
}

func must[In, Out any](t *testing.T, op func(context.Context, In) (Out, error), in In) Out {
	t.Helper()

	out, err := op(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

// seed makes Ticket 1 closed, 2 claimed, 3 blocked by 1 and 2, and 4 ready,
// on the Board "b", and the empty Board "empty".
func seed(t *testing.T) *ticket.Store {
	t.Helper()

	s := newStore(t)
	must(t, s.BoardCreate, ticket.BoardCreateInput{Name: "b"})
	must(t, s.BoardCreate, ticket.BoardCreateInput{Name: "empty"})
	must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "one" + evil})
	must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "two", Body: "line 1\nline 2" + evil})
	must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "three", BlockedBy: []int64{1, 2}})
	must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "four"})
	must(t, s.TicketClose, ticket.CloseInput{ID: 1, Agent: "a", Resolution: "done" + evil})

	id := int64(2)
	must(t, s.TicketClaim, ticket.ClaimInput{ID: &id, Agent: "impl" + evil})

	return s
}

func do(s *ticket.Store, method, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	Handler(s).ServeHTTP(w, r)

	return w
}

// check reads a page and checks its status and which texts it has and lacks.
func check(t *testing.T, s *ticket.Store, path string, status int, has, lacks []string) {
	t.Helper()

	w := do(s, http.MethodGet, "127.0.0.1:4680", path)
	body := w.Body.String()

	if w.Code != status {
		t.Errorf("%s: status %d, want %d: %s", path, w.Code, status, body)
	}

	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("%s: Content-Type %q", path, ct)
	}

	if !strings.HasSuffix(body, "</html>\n") {
		t.Errorf("%s: the page is not complete: %s", path, body)
	}

	for _, s := range has {
		if !strings.Contains(body, s) {
			t.Errorf("%s: no %q in: %s", path, s, body)
		}
	}

	// The page has one script of its own, and none from the text of agents.
	rest := strings.Replace(body, `<script src="/refresh.js" defer></script>`, "", 1)
	for _, s := range append(lacks, "<script") {
		if strings.Contains(rest, s) {
			t.Errorf("%s: unexpected %q in: %s", path, s, body)
		}
	}
}

func TestPages(t *testing.T) {
	const (
		escaped = `&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;`
		inText  = `&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt;`
	)

	check(t, newStore(t), "/", 200, []string{"There are no boards yet"}, []string{"<table"})

	s := seed(t)
	for _, path := range []string{"/", "/boards/b", "/tickets/1"} {
		check(t, s, path, 200, []string{"Database: <code>" + s.Path() + "</code>"}, nil)
	}

	check(t, s, "/", 200, []string{
		`<a href="/boards/b">b</a></th><td>1</td><td>1</td><td>1</td><td>1</td>`,
		`<progress value="1" max="4" aria-hidden="true"></progress> 1 of 4 closed</td>`, `<td>No tickets yet</td>`, `<a href="/boards/empty">`,
	}, nil)
	check(t, s, "/boards/empty", 200, []string{"This board has no tickets yet"}, []string{"<table"})
	check(t, s, "/boards/empty?state=ready", 200, []string{"This board has no ready tickets"}, nil)
	check(t, s, "/boards/b", 200, []string{
		`<a href="/boards/b" aria-current="page">all (4)</a>`,
		`<a href="/boards/b?state=ready">ready (1)</a>`,
		`<a href="/boards/b?state=blocked">blocked (1)</a>`,
		`<a href="/boards/b?state=claimed">claimed (1)</a>`,
		`<a href="/boards/b?state=closed">closed (1)</a>`,
		`<td class="id">1</td><th scope="row"><a href="/tickets/1">one` + escaped + `</a></th><td class="state closed">closed</td>`,
		`<td class="state claimed">claimed</td><td>impl` + escaped + `</td>`,
		`<td class="state blocked">blocked</td><td></td><td><a href="/tickets/1">1</a>, <a href="/tickets/2">2</a></td>`,
		`>four</a></th><td class="state ready">ready</td>`,
	}, nil)
	check(t, s, "/boards/b?state=claimed", 200, []string{
		`<a href="/boards/b?state=claimed" aria-current="page">`, ">two</a>",
	}, []string{">one", ">three", ">four"})

	check(t, s, "/tickets/1", 200, []string{
		`<h1><span class="id">1</span> one` + escaped + "</h1>", `<div class="text"><p>done` + inText + "</p>\n</div>", "<dt>Closed</dt>",
		`<h2 id="blocks">Blocks</h2>`, `<span class="id">3</span> three</a> <span class="state blocked">blocked</span>`,
	}, []string{"Claimed by", `id="blockers"`, "/tickets/2"})
	check(t, s, "/tickets/2", 200, []string{
		`<a href="/boards/b">b</a>`, `<dd class="state claimed">claimed</dd>`, "<dd>impl" + escaped + "</dd>",
		"<dt>Created</dt>", "<dt>Updated</dt>", " UTC</time>",
		"<p>line 1\nline 2" + inText + "</p>",
	}, []string{"<dt>Closed</dt>", `id="resolution"`})
	check(t, s, "/tickets/3", 200, []string{
		`<h2 id="blockers">Blockers</h2>`, `<span class="state closed">closed</span>`, `<div class="text"><p>done` + inText, `<span class="id">2</span> two</a> <span class="state claimed">claimed</span>`,
	}, []string{`id="blocks"`})
}

func TestMarkdown(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		has, lacks []string
	}{
		{"heading", "## Goal", []string{"<h2>Goal</h2>"}, nil},
		{"list", "- a\n- b\n\n1. c", []string{"<ul>\n<li>a</li>\n<li>b</li>\n</ul>", "<ol>\n<li>c</li>"}, nil},
		{"task list", "- [x] a\n- [ ] b", []string{
			`<li><input checked="" disabled="" type="checkbox"> a</li>`, `<li><input disabled="" type="checkbox"> b</li>`,
		}, nil},
		{"table", "|a|b|\n|:-:|--:|\n|1|2|", []string{
			`<th align="center">a</th>`, `<td align="center">1</td>`, `<td align="right">2</td>`,
		}, []string{"style="}},
		{"fenced code", "```go\na <b>\n  c\n```", []string{"<pre><code class=\"language-go\">a &lt;b&gt;\n  c\n</code></pre>"}, nil},
		{"script block", "<script>\nalert(1)\n</script>\n\nafter", []string{"&lt;script&gt;", "<p>after</p>"}, nil},
		{"inline HTML", `a <img src=x onerror="alert(1)"> b`, []string{`<p>a &lt;img src=x onerror=&quot;alert(1)&quot;&gt; b</p>`}, []string{"<img"}},
		{"HTML block", `<div onclick="alert(1)">a</div>`, []string{"&lt;div onclick="}, []string{"<div onclick"}},
		{"placeholder", "board create <name>", []string{"board create &lt;name&gt;"}, nil},
		{"link", "[a](https://example.com) https://example.org", []string{
			`<a href="https://example.com">a</a>`, `<a href="https://example.org">https://example.org</a>`,
		}, nil},
		{"javascript link", "[a](javascript:alert(1))", []string{`<a href="">a</a>`}, nil},
		{"javascript mixed case", "[a](JaVaScRiPt:alert(1))", []string{`<a href="">a</a>`}, nil},
		{"javascript entity", "[a](java&#115;cript&colon;alert(1))", []string{`<a href="">a</a>`}, nil},
		{"javascript entity tab", "[a](java&#9;script:alert(1))", nil, []string{"java\tscript"}},
		{"javascript leading control", "[a](&#1;javascript:alert(1))", nil, []string{"\"\x01javascript"}},
		{"javascript autolink", "<javascript:alert(1)>", []string{`<a href="">`}, nil},
		{"javascript reference", "[a]\n\n[a]: javascript:alert(1)", []string{`<a href="">a</a>`}, nil},
		{"javascript image", "![a](javascript:alert(1))", []string{`<img src="" alt="a">`}, nil},
		{"data link", "[a](data:text/html,x)", []string{`<a href="">a</a>`}, nil},
		{"link title", `[a](/x '" onclick="alert(1)')`, []string{`title="&quot; onclick=&quot;alert(1)"`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			must(t, s.BoardCreate, ticket.BoardCreateInput{Name: "b"})
			must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "**one**", Body: tc.text})
			must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "two", BlockedBy: []int64{1}})

			lacks := append([]string{`href="javascript`, `id="resolution"`}, tc.lacks...)
			check(t, s, "/tickets/1", 200, tc.has, lacks)

			// Titles are not markdown.
			check(t, s, "/boards/b", 200, []string{">**one**</a>"}, nil)

			// A Resolution, on its own Ticket and on the one it blocked.
			must(t, s.TicketUpdate, ticket.UpdateInput{ID: 1, Body: new(string)})
			must(t, s.TicketClose, ticket.CloseInput{ID: 1, Agent: "a", Resolution: tc.text})
			check(t, s, "/tickets/1", 200, tc.has, append([]string{`href="javascript`, `id="body"`}, tc.lacks...))
			check(t, s, "/tickets/2", 200, tc.has, append([]string{`href="javascript`}, tc.lacks...))
		})
	}
}

func TestErrorPages(t *testing.T) {
	s := seed(t)
	for path, status := range map[string]int{
		"/nope":                 404,
		"/boards/":              404,
		"/boards/nope":          404,
		"/tickets/99":           404,
		"/tickets/x":            400,
		"/tickets/0":            400,
		"/tickets/%3Cscript%3E": 400,
		"/boards/b?state=x":     400,
	} {
		check(t, s, path, status, []string{"<h1>" + http.StatusText(status) + "</h1>"}, nil)
	}

	// A failed read is not a missing Board or Ticket.
	s.Close()

	for _, path := range []string{"/", "/boards/b", "/boards/nope", "/tickets/1", "/tickets/99"} {
		check(t, s, path, 500, nil, nil)
	}
}

// A read can fail while BoardList still works: only what is really missing is a 404.
func TestFailedRead(t *testing.T) {
	for _, tc := range []struct{ breakage, exists, missing string }{
		{`ALTER TABLE tickets RENAME COLUMN body TO x`, "/tickets/1", "/tickets/99"},
		{`UPDATE tickets SET created_at = 'bad'`, "/boards/b", "/boards/nope"},
	} {
		path := filepath.Join(t.TempDir(), "test.db")

		s, err := ticket.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()

		must(t, s.BoardCreate, ticket.BoardCreateInput{Name: "b"})
		must(t, s.TicketCreate, ticket.CreateInput{Board: "b", Title: "one"})

		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		if _, err = db.Exec(tc.breakage); err != nil {
			t.Fatal(err)
		}

		check(t, s, tc.exists, 500, nil, nil)
		check(t, s, tc.missing, 404, nil, nil)
	}
}

func TestMethods(t *testing.T) {
	s := seed(t)
	if w := do(s, http.MethodHead, "localhost", "/tickets/1"); w.Code != 200 {
		t.Errorf("HEAD: status %d", w.Code)
	}

	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		for _, path := range []string{"/", "/boards/b", "/tickets/1", "/style.css", "/refresh.js", "/icon.svg"} {
			w := do(s, method, "localhost", path)
			if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s %s: status %d, Allow %q", method, path, w.Code, w.Header().Get("Allow"))
			}
		}
	}
}

func TestHost(t *testing.T) {
	s := seed(t)
	for host, status := range map[string]int{
		"127.0.0.1":           200,
		"127.0.0.1:4680":      200,
		"localhost":           200,
		"localhost:1":         200,
		"[::1]":               200,
		"[::1]:4680":          200,
		"":                    403,
		"evil.example":        403,
		"evil.example:4680":   403,
		"localhost.evil.com":  403,
		"127.0.0.1.evil.com":  403,
		"localhost:80.evil":   403,
		"localhost@evil.com":  403,
		"192.168.1.10:4680":   200,
		"[::2]:4680":          200,
		"evil.com:127.0.0.1":  403,
		"evil.com/@localhost": 403,
	} {
		w := do(s, http.MethodGet, host, "/boards/b")
		if w.Code != status {
			t.Errorf("Host %q: status %d, want %d", host, w.Code, status)
		}

		if status == 403 && (strings.Contains(w.Body.String(), "three") || strings.Contains(w.Body.String(), s.Path())) {
			t.Errorf("Host %q: the page shows tickets or the database path", host)
		}
	}
}

func TestHeaders(t *testing.T) {
	s := seed(t)

	for path, want := range map[string]string{
		"/style.css": "text/css", "/refresh.js": "text/javascript", "/icon.svg": "image/svg+xml",
	} {
		w := do(s, http.MethodGet, "localhost", path)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), want) {
			t.Errorf("%s: status %d, Content-Type %q", path, w.Code, w.Header().Get("Content-Type"))
		}
	}

	for _, w := range []*httptest.ResponseRecorder{
		do(s, http.MethodGet, "localhost", "/style.css"),
		do(s, http.MethodGet, "localhost", "/refresh.js"),
		do(s, http.MethodGet, "localhost", "/"),
		do(s, http.MethodGet, "localhost", "/nope"),
		do(s, http.MethodPost, "localhost", "/"),
		do(s, http.MethodGet, "evil.example", "/"),
	} {
		for name, want := range map[string]string{
			"Content-Security-Policy": "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "no-referrer",
			"Cache-Control":           "no-store",
		} {
			if got := w.Header().Get(name); got != want {
				t.Errorf("status %d: %s is %q, want %q", w.Code, name, got, want)
			}
		}
	}
}
