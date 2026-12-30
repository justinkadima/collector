// Command collector is a local-first Notion-style notes app: markdown files in a
// folder you own, indexed in SQLite, wrapped in a native desktop window.
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/justinkadima/collector/internal/app"
	"github.com/justinkadima/collector/internal/config"
	"github.com/justinkadima/collector/internal/index"
	"github.com/justinkadima/collector/internal/mcpsrv"
	"github.com/justinkadima/collector/internal/server"
	"github.com/justinkadima/collector/internal/vault"
)

//go:embed web
var embedded embed.FS

// The Dock icon for an unbundled executable; the .app bundle ships the .icns
// that scripts/icon.sh derives from the same drawing.
//
//go:embed assets/collector-512.png
var appIcon []byte

// version tracks the git tag without the leading v, so `git tag v0.1` and
// `collector -version` never disagree. Release builds can pin it:
//
//	go build -ldflags "-X main.version=0.2" -o collector .
var version = "0.7.6"

func main() {
	// `collector mcp` runs the Model Context Protocol server on stdin/stdout instead
	// of opening a window, so an agent can work on the same vault. It is a
	// subcommand rather than a flag because MCP clients configure a command line.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		runMCP(os.Args[2:])
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "reindex" {
		if err := runReindex(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}

	var (
		workspace = flag.String("w", "", "folder to open (defaults to the last workspace)")
		port      = flag.Int("port", 0, "port to listen on (0 picks a free one)")
		browser   = flag.Bool("browser", false, "open in the default browser instead of a native window")
		debug     = flag.Bool("debug", false, "enable the web inspector")
		showVer   = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("collector " + version)
		return
	}

	web, err := fs.Sub(embedded, "web")
	if err != nil {
		log.Fatal(err)
	}

	store := config.Load()
	srv := server.New(store, web, "")
	defer srv.Close()

	root := *workspace
	if root == "" {
		root = store.Get().LastWorkspace
	}
	if root != "" {
		if _, err := srv.OpenWorkspace(root); err != nil {
			log.Printf("could not open %s: %v", root, err)
		} else {
			log.Printf("workspace: %s", root)
		}
	}

	url, err := srv.Listen(*port)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}

	title := "Collector"
	if ws := store.Get().LastWorkspace; ws != "" {
		title = "Collector — " + filepath.Base(ws)
	}

	if *browser || os.Getenv("COLLECTOR_BROWSER") == "1" {
		fmt.Printf("collector running at %s\n", url)
		if os.Getenv("COLLECTOR_NO_OPEN") != "1" {
			_ = openBrowser(url)
		}
		waitForSignal()
		return
	}

	if err := app.Run(url, title, *debug, appIcon); err != nil {
		log.Printf("native window unavailable (%v); falling back to the browser", err)
		fmt.Printf("collector running at %s\n", url)
		_ = openBrowser(url)
		waitForSignal()
	}
}

// runReindex is an explicit offline maintenance command. It never opens the
// last-used workspace implicitly and never removes vault files.
func runReindex(args []string) error {
	flags := flag.NewFlagSet("reindex", flag.ContinueOnError)
	workspace := flags.String("w", "", "vault folder to reindex (required; close Collector and MCP first)")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *workspace == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: collector reindex -w /path/to/vault (close Collector and MCP first)")
	}
	count, err := index.RebuildVault(*workspace)
	if err != nil {
		return err
	}
	fmt.Printf("Rebuilt search index for %d pages. Notes, attachments and trash were not rewritten.\n", count)
	return nil
}

// runMCP serves the vault over stdio. stdout is the protocol channel, so
// diagnostics go to stderr only.
func runMCP(args []string) {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	workspace := fs.String("w", "", "folder to serve (defaults to the last workspace)")
	verbose := fs.Bool("log", false, "log tool calls to stderr")
	fs.Parse(args)

	root := *workspace
	if root == "" {
		root = config.Load().Get().LastWorkspace
	}
	if root == "" {
		log.Fatal("no vault: pass -w /path/to/vault or open one in collector first")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		log.Fatalf("workspace %s: %v", root, err)
	}
	v, err := vault.New(abs)
	if err != nil {
		log.Fatalf("open vault %s: %v", abs, err)
	}
	ix, err := index.Open(v.IndexPath())
	if err != nil {
		log.Fatalf("open index: %v", err)
	}
	defer ix.Close()
	if err := mcpsrv.Sync(v, ix); err != nil {
		log.Fatalf("index %s: %v", abs, err)
	}

	log.SetOutput(os.Stderr)
	log.SetPrefix("collector mcp: ")
	if *verbose {
		log.Printf("serving %s", abs)
	}
	srv := mcpsrv.New(v, ix)
	if err := srv.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatalf("mcp: %v", err)
	}
}

func waitForSignal() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
}

func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
