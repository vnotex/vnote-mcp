package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "dev"

func main() {
	var opts options
	flag.StringVar(&opts.cli, "cli", "vnote-cli", "path to the VNote CLI with RPC v1 support")
	flag.StringVar(&opts.backend, "backend", "auto", "VNote CLI backend: auto, http or local")
	flag.BoolVar(&opts.allowWrite, "allow-write", false, "enable conditional note writes; requires notes:write")
	flag.BoolVar(&opts.allowLive, "allow-live", false, "allow unsaved desktop reads; requires notes:read-live")
	showVersion := flag.Bool("version", false, "print the server version and exit")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: vnote-mcp [options]")
		fmt.Fprintln(os.Stderr, "MCP over stdio. Saved reads only by default. Supply VNOTE_API_TOKEN through the launcher environment.")
		fmt.Fprintln(os.Stderr, "VNOTE_API_URL pins HTTP. Local mode requires notes:offline; local writes also need notes:offline-write.")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 || opts.cli == "" || (opts.backend != "auto" && opts.backend != "http" && opts.backend != "local") {
		flag.Usage()
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println("vnote-mcp", version)
		return
	}
	if err := newServer(opts).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "MCP stdio session failed")
		os.Exit(1)
	}
}
