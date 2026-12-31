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

// Package webui offers read-only web pages that show the Boards and Tickets of a store.
package webui

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"

	ticket "github.com/henomis/shortribs"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/util"
)

//go:embed pages.html style.css refresh.js icon.svg
var files embed.FS

var pages = template.Must(template.New("").
	Funcs(template.FuncMap{"markdown": markdown, "total": total}).
	ParseFS(files, "pages.html"))

// md has the default parsers of goldmark except the two for raw HTML. Without
// them HTML is escaped text; with them goldmark drops it, and "<name>" is lost.
var md = goldmark.New(
	goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(slices.DeleteFunc(parser.DefaultBlockParsers(), parsesHTML)...),
		parser.WithInlineParsers(slices.DeleteFunc(parser.DefaultInlineParsers(), parsesHTML)...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)),
	goldmark.WithExtensions(extension.GFM),
	// The default is a style attribute, which the Content-Security-Policy blocks.
	goldmark.WithRendererOptions(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
)

func parsesHTML(p util.PrioritizedValue) bool {
	return p.Value == any(parser.NewHTMLBlockParser()) || p.Value == any(parser.NewRawHTMLParser())
}

// markdown formats text that agents wrote, which is not trusted.
// shortcut: some crafted text is slow or very large to render, limit the size
// if Tickets ever hold text from outside the machine.
func markdown(text string) (template.HTML, error) {
	var buf bytes.Buffer

	err := md.Convert([]byte(text), &buf)

	return template.HTML(buf.String()), err //nolint:gosec // md escapes HTML and drops dangerous links
}

func total(c ticket.Counts) int { return c.Ready + c.Blocked + c.Claimed + c.Closed }

type handler struct{ store *ticket.Store }

// Handler serves the pages. The caller keeps ownership of store, and must not
// close it while the handler is in use.
func Handler(store *ticket.Store) http.Handler {
	h := handler{store}

	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", h.boards)
	mux.HandleFunc("/boards/{name}", h.board)
	mux.HandleFunc("/tickets/{id}", h.ticket)

	for _, name := range []string{"style.css", "refresh.js", "icon.svg"} {
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, files, name)
		})
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "There is no such page.")
	})

	return protect(mux)
}

// protect sets the security headers and refuses requests that next must not see.
func protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")

		// A site that points its own name at this machine (DNS rebinding) sends that name as Host.
		// An IP address cannot be pointed elsewhere, so any is fine.
		host := (&url.URL{Host: r.Host}).Hostname()
		if _, err := netip.ParseAddr(host); err != nil && host != "localhost" {
			fail(w, http.StatusForbidden, "Open this page with an IP address or localhost, not another name.")
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, http.StatusMethodNotAllowed, "These pages are read-only.")

			return
		}

		next.ServeHTTP(w, r)
	})
}

func (h handler) boards(w http.ResponseWriter, r *http.Request) {
	out, err := h.store.BoardList(r.Context(), ticket.BoardListInput{})
	if err != nil {
		failInternal(w, err)
		return
	}

	render(w, http.StatusOK, "boards", struct {
		DB     string
		Boards []ticket.Board
	}{h.store.Path(), out.Boards})
}

// filter is a link that shows only the Tickets in one State.
type filter struct {
	State ticket.State
	Count int
}

func (h handler) board(w http.ResponseWriter, r *http.Request) {
	name, state := r.PathValue("name"), ticket.State(r.URL.Query().Get("state"))

	switch state {
	case "", ticket.Ready, ticket.Blocked, ticket.Claimed, ticket.Closed:
	default:
		fail(w, http.StatusBadRequest, fmt.Sprintf("%q is not a state: use ready, blocked, claimed or closed.", state))
		return
	}

	// The error of TicketList does not say if the Board is missing, BoardList does.
	list, listErr := h.store.TicketList(r.Context(), ticket.ListInput{Board: name, State: state})

	all, err := h.store.BoardList(r.Context(), ticket.BoardListInput{})
	if err != nil {
		failInternal(w, err)
		return
	}

	i := slices.IndexFunc(all.Boards, func(b ticket.Board) bool { return b.Name == name })
	if i < 0 {
		fail(w, http.StatusNotFound, fmt.Sprintf("There is no board %q.", name))
		return
	}

	if listErr != nil {
		failInternal(w, listErr)
		return
	}

	c := all.Boards[i].Counts
	render(w, http.StatusOK, "board", struct {
		DB      string
		Name    string
		State   ticket.State
		Counts  ticket.Counts
		Filters []filter
		Tickets []ticket.Ticket
	}{
		h.store.Path(), name, state, c,
		[]filter{
			{ticket.Ready, c.Ready},
			{ticket.Blocked, c.Blocked},
			{ticket.Claimed, c.Claimed},
			{ticket.Closed, c.Closed},
		},
		list.Tickets,
	})
}

func (h handler) ticket(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, http.StatusBadRequest, fmt.Sprintf("%q is not a ticket id: use a positive number.", r.PathValue("id")))
		return
	}

	var list ticket.ListOutput

	t, err := h.store.TicketGet(r.Context(), ticket.GetInput{ID: id})
	if err == nil {
		list, err = h.store.TicketList(r.Context(), ticket.ListInput{Board: t.Board})
	}

	if err != nil {
		missing, probeErr := h.ticketMissing(r.Context(), id)

		switch {
		case probeErr != nil:
			failInternal(w, probeErr)
		case missing:
			fail(w, http.StatusNotFound, fmt.Sprintf("There is no ticket %d.", id))
		default:
			failInternal(w, err)
		}

		return
	}

	blocks := slices.DeleteFunc(list.Tickets, func(o ticket.Ticket) bool { return !slices.Contains(o.BlockedBy, id) })
	render(w, http.StatusOK, "ticket", struct {
		ticket.FullTicket

		DB     string
		Blocks []ticket.Ticket
	}{t, h.store.Path(), blocks})
}

// ticketMissing tells an unknown Ticket from a failed read, which the errors
// of the library do not: it is missing if every Board can be read without finding it.
func (h handler) ticketMissing(ctx context.Context, id int64) (bool, error) {
	all, err := h.store.BoardList(ctx, ticket.BoardListInput{})
	if err != nil {
		return false, err
	}

	for _, b := range all.Boards {
		var list ticket.ListOutput

		list, err = h.store.TicketList(ctx, ticket.ListInput{Board: b.Name})
		if err != nil {
			return false, err
		}

		if slices.ContainsFunc(list.Tickets, func(t ticket.Ticket) bool { return t.ID == id }) {
			return false, nil
		}
	}

	return true, nil
}

func failInternal(w http.ResponseWriter, err error) {
	fail(w, http.StatusInternalServerError, "Cannot read the tickets: "+err.Error())
}

func fail(w http.ResponseWriter, status int, message string) {
	render(w, status, "error", struct{ Title, Message string }{http.StatusText(status), message})
}

// render writes a page only when it is complete, so an error never sends half of it.
func render(w http.ResponseWriter, status int, page string, data any) {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, page, data); err != nil {
		http.Error(w, "Cannot show this page: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}
