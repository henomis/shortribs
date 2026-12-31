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

// Command shortribs offers the operations of the ticket library on the command
// line and as an MCP server over stdio, and shows the tickets as web pages.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	ticket "github.com/henomis/shortribs"
	"github.com/henomis/shortribs/mcpserver"
	"github.com/henomis/shortribs/webui"
)

const (
	mcpCommand = "mcp"
	webCommand = "web"
	bodyField  = "body"
	maxWords   = 2 // in the name of a command

	headerTimeout = 5 * time.Second // for a client of the web pages to send its request
)

type command struct {
	tool string // MCP tool name, the command has spaces instead of underscores
	help string
	in   any // pointer to the Input struct that run uses
	run  func(context.Context, *ticket.Store) (any, error)
}

func op[In, Out any](tool, help string, method func(*ticket.Store, context.Context, In) (Out, error)) command {
	in := new(In)

	return command{tool, help, in, func(ctx context.Context, s *ticket.Store) (any, error) {
		return method(s, ctx, *in)
	}}
}

var commands = []command{
	op("board_create", "Create an empty board: the set of tickets for one feature.",
		(*ticket.Store).BoardCreate),
	op("board_list", "List all boards with their number of tickets in each state.",
		(*ticket.Store).BoardList),
	op("board_delete", "Permanently delete a board and all its tickets.\n"+
		"An agent MUST ask a human, and get a yes for this specific board, before running this.\n"+
		"Refused while agents hold claims on the board, unless --force is given.",
		(*ticket.Store).BoardDelete),
	op("ticket_create", "Add a ticket, a unit of work that one agent can carry out, to a board.",
		(*ticket.Store).TicketCreate),
	op("ticket_update", "Edit a ticket that is not closed. Only the given fields change.\n"+
		"Adding a blocker that is still open to a claimed ticket releases its claim.",
		(*ticket.Store).TicketUpdate),
	op("ticket_list", "List the tickets of a board, oldest first, without their bodies.",
		(*ticket.Store).TicketList),
	op("ticket_get", "Show one ticket in full, with the state and resolution of each ticket that blocks it.",
		(*ticket.Store).TicketGet),
	op("ticket_claim", "Claim a ticket before working on it, so that no other agent takes it. "+
		"Pass either id or --board.\n"+
		"An agent can hold one claim per board. If the board has no ready ticket, only its counts are shown:\n"+
		"it is finished if ready, blocked and claimed are all 0, otherwise other agents are still working.",
		(*ticket.Store).TicketClaim),
	op("ticket_release", "Give up the claim on a ticket without closing it, so that another agent can claim it.\n"+
		"Release another agent's claim only if that agent is dead: claims never expire.",
		(*ticket.Store).TicketRelease),
	op("ticket_close", "Close a ticket for good when its work is done or not needed. There is no reopen.\n"+
		"It must be claimed by the agent, or be ready. If a blocked ticket is not needed, remove its blockers first.\n"+
		"Closing unblocks dependent tickets, whatever the resolution says. Shows the tickets this made ready.",
		(*ticket.Store).TicketClose),
	{mcpCommand, "Serve the board and ticket commands as MCP tools over stdio.", &struct{}{}, serveMCP},
	{webCommand, "Show the boards and tickets as read-only web pages, until Ctrl-C.\n" +
		"Only programs on this machine can open them, unless --host says otherwise. There is no login.", &web, serveWeb},
}

var web = struct {
	Host string `json:"host,omitempty" jsonschema:"IP address to listen on, 0.0.0.0 for all (default 127.0.0.1)"`
	Port int64  `json:"port,omitempty" jsonschema:"port to listen on, 0 for any free one (default 4680)"`
}{"127.0.0.1", 4680}

func serveMCP(ctx context.Context, s *ticket.Store) (any, error) {
	server := mcp.NewServer(&mcp.Implementation{Name: "shortribs", Version: version()}, nil)
	mcpserver.Register(server, s)

	return nil, server.Run(ctx, &mcp.StdioTransport{})
}

func serveWeb(ctx context.Context, s *ticket.Store) (any, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// An empty host would listen on every address, and the pages refuse most names.
	if _, err := netip.ParseAddr(web.Host); err != nil {
		return nil, fmt.Errorf("--host must be an IP address, such as 127.0.0.1 or 0.0.0.0, not %q", web.Host)
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(web.Host, strconv.FormatInt(web.Port, 10)))
	if err != nil {
		return nil, fmt.Errorf("%w (use --port or --host to choose another address)", err)
	}

	server := &http.Server{Handler: webui.Handler(s), ReadHeaderTimeout: headerTimeout}
	failed := make(chan error, 1)

	go func() { failed <- server.Serve(listener) }()

	fmt.Printf("http://%s  (Ctrl-C to stop)\n", listener.Addr())

	select {
	case err = <-failed:
		return nil, err
	case <-ctx.Done():
	}

	// A page still loading gets a moment to finish, then the exit cuts it off.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()

	_ = server.Shutdown(ctx)

	return nil, nil
}

// released is the version of a released binary, set when it is built.
var released string

// version returns the version shortribs was built from: the tag of a release,
// or what the Go toolchain recorded, a tag when installed with "go install"
// and a commit otherwise.
func version() string {
	if released != "" {
		return released
	}

	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}

	return "(unknown)"
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "shortribs:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	for _, c := range commands {
		words := strings.Split(c.tool, "_")
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			return c.exec(args[len(words):])
		}
	}

	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version") {
		fmt.Println("shortribs", version())
		return nil
	}

	for _, a := range args[:min(maxWords, len(args))] {
		if a == "help" || a == "-h" || a == "-help" || a == "--help" {
			fmt.Print("Short-lived tickets shared by the coding agents working on one repo.\n\nCommands:\n")

			for _, c := range commands {
				summary, _, _ := strings.Cut(c.help, "\n")
				fmt.Printf("  %-15s %s\n", c.name(), summary)
			}

			fmt.Print("\nRun 'shortribs <command> --help' for its arguments, " +
				"or 'shortribs --version' for the version.\n")

			return nil
		}
	}

	return fmt.Errorf("unknown command %q, run 'shortribs --help' for the list", strings.Join(args, " "))
}

func (c command) name() string { return strings.ReplaceAll(c.tool, "_", " ") }

// fields binds each field of the Input struct to a flag, or to the positional
// argument. It also returns the names of the required ones.
func (c command) fields() (flags, positional *flag.FlagSet, required []string) {
	flags = flag.NewFlagSet(c.tool, flag.ContinueOnError)
	positional = flag.NewFlagSet(c.tool, flag.ContinueOnError)

	in := reflect.ValueOf(c.in).Elem()
	for i := range in.NumField() {
		tag := in.Type().Field(i).Tag
		name, omitempty, _ := strings.Cut(tag.Get("json"), ",")
		name = strings.ReplaceAll(name, "_", "-")
		usage := tag.Get("jsonschema")

		if omitempty == "" {
			required = append(required, name)
			usage += " (required)"
		}

		if name == bodyField {
			usage += `; "-" reads it from stdin`
		}

		fs := flags
		if name == "id" || name == "name" {
			fs = positional
		}

		switch p := in.Field(i).Addr().Interface().(type) {
		case *bool:
			fs.BoolVar(p, name, false, usage)
		case *int64:
			// Not Int64Var, which reads 010 as octal, so as another ticket.
			fs.Func(name, usage, func(s string) (err error) {
				*p, err = strconv.ParseInt(s, 10, 64)
				return err
			})
		case **int64: // stays nil if the argument is absent
			fs.Func(name, usage, func(s string) error {
				id, err := strconv.ParseInt(s, 10, 64)
				*p = &id

				return err
			})
		case *[]int64:
			fs.Func(name, usage+"; separated by commas", func(s string) error {
				for id := range strings.SplitSeq(s, ",") {
					n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
					if err != nil {
						return err
					}

					*p = append(*p, n)
				}

				return nil
			})
		case *string:
			fs.Func(name, usage, func(s string) (err error) {
				*p, err = text(name, s)
				return err
			})
		case **string: // stays nil if the flag is absent
			fs.Func(name, usage, func(s string) error {
				s, err := text(name, s)
				*p = &s

				return err
			})
		case *ticket.State:
			fs.Func(name, usage, func(s string) error {
				*p = ticket.State(s)
				return nil
			})
		default:
			panic(fmt.Sprintf("%s: no flag for a field of type %T", c.tool, p))
		}
	}

	return flags, positional, required
}

func text(name, value string) (string, error) {
	if name != bodyField || value != "-" {
		return value, nil
	}

	data, err := io.ReadAll(os.Stdin)

	return string(data), err
}

func (c command) exec(args []string) error {
	flags, positional, required := c.fields()
	flags.SetOutput(io.Discard) // main prints the error
	db := flags.String("db", "", "database `file` (default shortribs.db in the git directory shared by all worktrees)")

	asJSON := new(bool)
	if c.tool != mcpCommand && c.tool != webCommand {
		flags.BoolVar(asJSON, "json", false, "print the same JSON structure that the MCP tool returns")
	}

	given := map[string]bool{}
	mark := func(f *flag.Flag) { given[f.Name] = true }
	// Parse stops at each positional argument, but flags may follow it.
	for {
		if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
			c.printHelp(flags, positional, required)
			return nil
		} else if err != nil {
			return fmt.Errorf("%w, run 'shortribs %s --help'", err, c.name())
		}

		if flags.NArg() == 0 {
			break
		}

		arg := flags.Arg(0)
		args = flags.Args()[1:]

		var free *flag.Flag

		positional.VisitAll(func(f *flag.Flag) { free = f })

		if free == nil || given[free.Name] {
			return fmt.Errorf("unexpected argument %q, run 'shortribs %s --help'", arg, c.name())
		}

		if err := positional.Set(free.Name, arg); err != nil {
			return fmt.Errorf("invalid %s %q: %w", free.Name, arg, err)
		}

		positional.Visit(mark)
	}

	flags.Visit(mark)

	for _, name := range required {
		if !given[name] {
			if positional.Lookup(name) == nil {
				name = "--" + name
			}

			return fmt.Errorf("%s is required, run 'shortribs %s --help'", name, c.name())
		}
	}

	if !given["db"] {
		path, err := ticket.DefaultPath()
		if err != nil {
			return fmt.Errorf("%w (use --db)", err)
		}

		*db = path
	}

	store, err := ticket.Open(*db)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	out, err := c.run(context.Background(), store)
	if err != nil || out == nil {
		return err
	}

	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(out)
	}

	_, err = fmt.Print(format(out))

	return err
}

func (c command) printHelp(flags, positional *flag.FlagSet, required []string) {
	fmt.Printf("Usage: shortribs %s", c.name())
	positional.VisitAll(func(f *flag.Flag) {
		if slices.Contains(required, f.Name) {
			fmt.Printf(" <%s>", f.Name)
		} else {
			fmt.Printf(" [<%s>]", f.Name)
		}
	})
	fmt.Printf(" [flags]\n\n%s\n\n", c.help)
	positional.VisitAll(func(f *flag.Flag) {
		fmt.Printf("Argument, before or after the flags:\n  %s\n    \t%s\n\n", f.Name, f.Usage)
	})
	fmt.Println("Flags:")
	flags.SetOutput(os.Stdout)
	flags.PrintDefaults()
}
