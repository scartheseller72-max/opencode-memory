// opencode-memory is a persistent memory store for OpenCode Desktop,
// built as a single Go binary with three faces:
//
//   - "serve" — HTTP API mirroring the desktop sidecar conventions
//     (loopback, Basic auth opencode:<password>, CORS for oc://renderer)
//   - "mcp"   — Model Context Protocol server over stdio, so the opencode
//     agent itself can store and recall memories as tools
//   - CLI     — add/get/list/search/rm/stats/prune/kv/export/import
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"opencode-memory/internal/mcp"
	"opencode-memory/internal/server"
	"opencode-memory/internal/store"
)

const usage = `opencode-memory — persistent memory for OpenCode Desktop

USAGE:
  opencode-memory serve   [--host 127.0.0.1] [--port 4124] [--db PATH] [--password PW]
  opencode-memory mcp     [--db PATH]
  opencode-memory add     --content TEXT [--kind note|fact|decision|snippet|task]
                          [--project P] [--session S] [--title T] [--importance N]
                          (reads stdin when --content is "-")
  opencode-memory get     ID
  opencode-memory list    [--project P] [--kind K] [--limit N] [--offset N]
  opencode-memory search  QUERY [--project P] [--limit N]
  opencode-memory recall  [QUERY] [--project P] [--limit N] [--min-importance N]
  opencode-memory rm      ID
  opencode-memory stats
  opencode-memory prune   [--older-than DAYS] [--min-importance N]
  opencode-memory kv      get|set|del KEY [VALUE]
  opencode-memory export  [FILE]     (default stdout; "-" = stdout)
  opencode-memory import  FILE       ("-" = stdin)
  opencode-memory version

ENV:
  OPENCODE_MEMORY_DB      override the database path
  OPENCODE_MEMORY_PASSWORD override the serve password

DB PATH resolution (first match wins):
  1. OPENCODE_MEMORY_DB
  2. $XDG_STATE_HOME/opencode-memory/memory.sqlite
     (the desktop app sets XDG_STATE_HOME to its userData dir)
  3. <user config dir>/opencode-memory/memory.sqlite
`

func main() {
	log.SetFlags(0)
	log.SetPrefix("opencode-memory: ")
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
	args := os.Args[1:]
	switch args[0] {
	case "serve":
		cmdServe(args[1:])
	case "mcp":
		cmdMCP(args[1:])
	case "add":
		cmdAdd(args[1:])
	case "get":
		cmdGet(args[1:])
	case "list":
		cmdList(args[1:])
	case "search":
		cmdSearch(args[1:])
	case "recall":
		cmdRecall(args[1:])
	case "rm":
		cmdRm(args[1:])
	case "stats":
		cmdStats(args[1:])
	case "prune":
		cmdPrune(args[1:])
	case "kv":
		cmdKV(args[1:])
	case "export":
		cmdExport(args[1:])
	case "import":
		cmdImport(args[1:])
	case "version", "--version", "-v":
		fmt.Println("opencode-memory " + server.Version)
	case "help", "--help", "-h":
		fmt.Fprint(os.Stdout, usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usage)
		os.Exit(1)
	}
}

// ---- db path ----

func dbPath() string {
	if v := os.Getenv("OPENCODE_MEMORY_DB"); v != "" {
		return v
	}
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "opencode-memory", "memory.sqlite")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "opencode-memory", "memory.sqlite")
}

func openStore(flagDB string) (*store.Store, error) {
	path := flagDB
	if path == "" {
		path = dbPath()
	}
	return store.Open(path)
}

// ---- flag parsing ----

// flagArgs parses "--key value" and "--flag" style arguments.
type flagArgs struct {
	vals  map[string]string
	flags map[string]bool
	rest  []string
}

func parseFlags(args []string) *flagArgs {
	f := &flagArgs{vals: map[string]string{}, flags: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			f.rest = append(f.rest, a)
			continue
		}
		name := strings.TrimPrefix(a, "--")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			f.vals[name[:eq]] = name[eq+1:]
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			f.vals[name] = args[i+1]
			i++
		} else {
			f.flags[name] = true
		}
	}
	return f
}

func (f *flagArgs) str(name, def string) string {
	if v, ok := f.vals[name]; ok {
		return v
	}
	return def
}

func (f *flagArgs) int(name string, def int) int {
	if v, ok := f.vals[name]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func (f *flagArgs) has(name string) bool { return f.flags[name] || f.vals[name] != "" }

// ---- commands ----

func cmdServe(args []string) {
	f := parseFlags(args)
	host := f.str("host", "127.0.0.1")
	port := f.int("port", 4124)
	db, err := openStore(f.str("db", ""))
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer db.Close()

	password := os.Getenv("OPENCODE_MEMORY_PASSWORD")
	if password == "" {
		password = f.str("password", "")
	}
	if password == "" {
		password, err = server.PasswordFromEnv(db, "OPENCODE_MEMORY_PASSWORD", randomPassword())
		if err != nil {
			log.Fatalf("resolve password: %v", err)
		}
	}

	srv := server.New(server.Options{Host: host, Port: port, Password: password, DB: db, Logger: log.Default()})
	addr, err := srv.Listen()
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	log.Printf("memory API on http://%s (user: opencode, password: %s)", addr, password)
	log.Printf("database: %s", db.Path())
	log.Printf("health: curl -s -u opencode:%s http://%s/healthz", password, addr)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Printf("shutting down")
	_ = srv.Stop()
}

func cmdMCP(args []string) {
	f := parseFlags(args)
	db, err := openStore(f.str("db", ""))
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer db.Close()
	srv := mcp.New(db)
	if err := srv.Run(os.Stdin, os.Stdout); err != nil {
		log.Fatalf("mcp: %v", err)
	}
}

func cmdAdd(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	content := f.str("content", "")
	if content == "-" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			log.Fatalf("read stdin: %v", err)
		}
		content = strings.TrimSpace(string(b))
	}
	if strings.TrimSpace(content) == "" {
		log.Fatalf("--content is required (use '-' to read from stdin)")
	}
	var md map[string]any
	if raw := f.str("metadata", ""); raw != "" {
		if err := json.Unmarshal([]byte(raw), &md); err != nil {
			log.Fatalf("--metadata must be JSON: %v", err)
		}
	}
	m, err := db.Create(store.NewMemory{
		Kind:       f.str("kind", "note"),
		Project:    f.str("project", ""),
		Session:    f.str("session", ""),
		Title:      f.str("title", ""),
		Content:    content,
		Importance: f.int("importance", 2),
		Metadata:   md,
	})
	if err != nil {
		log.Fatalf("add: %v", err)
	}
	printJSON(m)
}

func cmdGet(args []string) {
	f := parseFlags(args)
	if len(f.rest) != 1 {
		log.Fatalf("usage: opencode-memory get ID")
	}
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	m, err := db.Get(f.rest[0])
	if err != nil {
		log.Fatalf("get: %v", err)
	}
	printJSON(m)
}

func cmdList(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	mems, err := db.List(store.ListOptions{
		Project: f.str("project", ""),
		Session: f.str("session", ""),
		Kind:    f.str("kind", ""),
		Limit:   f.int("limit", 20),
		Offset:  f.int("offset", 0),
	})
	if err != nil {
		log.Fatalf("list: %v", err)
	}
	printJSON(mems)
}

func cmdSearch(args []string) {
	f := parseFlags(args)
	if len(f.rest) < 1 {
		log.Fatalf("usage: opencode-memory search QUERY")
	}
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	mems, err := db.List(store.ListOptions{
		Project: f.str("project", ""),
		Kind:    f.str("kind", ""),
		Query:   strings.Join(f.rest, " "),
		Limit:   f.int("limit", 20),
	})
	if err != nil {
		log.Fatalf("search: %v", err)
	}
	printJSON(mems)
}

func cmdRecall(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	q := strings.Join(f.rest, " ")
	mems, err := db.Recall(q, f.str("project", ""), f.int("limit", 10), f.int("min-importance", 0))
	if err != nil {
		log.Fatalf("recall: %v", err)
	}
	printJSON(mems)
}

func cmdRm(args []string) {
	f := parseFlags(args)
	if len(f.rest) != 1 {
		log.Fatalf("usage: opencode-memory rm ID")
	}
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	if err := db.Delete(f.rest[0]); err != nil {
		log.Fatalf("rm: %v", err)
	}
	fmt.Println("deleted " + f.rest[0])
}

func cmdStats(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	st, err := db.Stats()
	if err != nil {
		log.Fatalf("stats: %v", err)
	}
	st.DBPath = db.Path()
	printJSON(st)
}

func cmdPrune(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	days := f.int("older-than", 90)
	if days < 0 {
		days = 90
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	n, err := db.Prune(cutoff, f.int("min-importance", 2))
	if err != nil {
		log.Fatalf("prune: %v", err)
	}
	fmt.Printf("pruned %d memories (importance < %d, updated before %s)\n",
		n, f.int("min-importance", 2), cutoff.Format("2006-01-02"))
}

func cmdKV(args []string) {
	f := parseFlags(args)
	if len(f.rest) < 1 {
		log.Fatalf("usage: opencode-memory kv get|set|del KEY [VALUE]")
	}
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	op := f.rest[0]
	switch op {
	case "get":
		if len(f.rest) != 2 {
			log.Fatalf("usage: opencode-memory kv get KEY")
		}
		v, ok, err := db.KVGet(f.rest[1])
		if err != nil {
			log.Fatalf("kv get: %v", err)
		}
		if !ok {
			log.Fatalf("key %q not found", f.rest[1])
		}
		fmt.Println(v)
	case "set":
		if len(f.rest) != 3 {
			log.Fatalf("usage: opencode-memory kv set KEY VALUE")
		}
		if err := db.KVSet(f.rest[1], f.rest[2]); err != nil {
			log.Fatalf("kv set: %v", err)
		}
	case "del":
		if len(f.rest) != 2 {
			log.Fatalf("usage: opencode-memory kv del KEY")
		}
		if err := db.KVDelete(f.rest[1]); err != nil {
			log.Fatalf("kv del: %v", err)
		}
	default:
		log.Fatalf("unknown kv op %q (want get|set|del)", op)
	}
}

func cmdExport(args []string) {
	f := parseFlags(args)
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	lines, err := db.ExportLines()
	if err != nil {
		log.Fatalf("export: %v", err)
	}
	dest := os.Stdout
	if len(f.rest) == 1 && f.rest[0] != "-" {
		fh, err := os.Create(f.rest[0])
		if err != nil {
			log.Fatalf("export: %v", err)
		}
		defer fh.Close()
		dest = fh
	}
	for _, l := range lines {
		fmt.Fprintln(dest, l)
	}
}

func cmdImport(args []string) {
	f := parseFlags(args)
	if len(f.rest) != 1 {
		log.Fatalf("usage: opencode-memory import FILE (or - for stdin)")
	}
	db := mustOpen(f.str("db", ""))
	defer db.Close()
	var in io.Reader = os.Stdin
	if f.rest[0] != "-" {
		fh, err := os.Open(f.rest[0])
		if err != nil {
			log.Fatalf("import: %v", err)
		}
		defer fh.Close()
		in = fh
	}
	n, err := db.ImportReader(in)
	if err != nil {
		log.Fatalf("import: %v", err)
	}
	fmt.Printf("imported %d records\n", n)
}

func mustOpen(dbFlag string) *store.Store {
	db, err := openStore(dbFlag)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	return db
}

func printJSON(v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		log.Fatalf("encode: %v", err)
	}
	fmt.Println(string(b))
}

func randomPassword() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "opencode-memory"
	}
	return hex.EncodeToString(b)
}