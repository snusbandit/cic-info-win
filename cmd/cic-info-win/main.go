package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"cic-info-win/internal/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "HTTP listen address")
	noBrowser := flag.Bool("no-browser", false, "Do not auto-open the web browser")
	dbPath := flag.String("db", "", "Optional custom JSON firmware database override")
	idleTimeout := flag.Duration("idle-timeout", 90*time.Second, "Exit automatically after browser tab closes (0 disables)")
	flag.Parse()

	srv, err := web.NewServer(*dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize server: %v\n", err)
		os.Exit(1)
	}

	if err := srv.ListenAndServe(*addr, !*noBrowser, *idleTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}
