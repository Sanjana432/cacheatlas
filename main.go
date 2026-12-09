package main

import (
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"time"
)

//go:embed web/*
var web embed.FS

var defaults = Config{Sets: 4, Ways: 1, LineBytes: 16}

type Example struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Trace       string `json:"trace"`
	Config      Config `json:"config"`
}

func example(name string) (Example, error) {
	entry := Example{Config: defaults}
	switch name {
	case "conflict":
		entry.Title = "Set collision"
		entry.Description = "Two blocks map to the same set. Each pair stays within one block before switching."
		for pass := 0; pass < 6; pass++ {
			entry.Trace += "0x100\n0x104\n0x140\n0x144\n"
		}
	case "stride":
		entry.Title = "Sequential stride"
		entry.Description = "Two passes read six cache lines at a four-byte stride. The working set exceeds four lines."
		for pass := 0; pass < 2; pass++ {
			for offset := uint64(0); offset < 96; offset += 4 {
				entry.Trace += hex(0x200+offset) + "\n"
			}
		}
	default:
		return Example{}, errors.New("choose the conflict or stride example")
	}
	return entry, nil
}

type analysisRequest struct {
	Trace  string `json:"trace"`
	Config Config `json:"config"`
}

func sendJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func sendError(w http.ResponseWriter, code int, message string) {
	sendJSON(w, code, map[string]string{"error": message})
}

func analyzeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		sendError(w, 405, "use POST")
		return
	}
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if media != "application/json" {
		sendError(w, 415, "send an application/json request")
		return
	}

	// Allow for JSON escapes even when the decoded trace is within its own limit.
	req.Body = http.MaxBytesReader(w, req.Body, 6*maxTraceBytes+1024)
	decoder := json.NewDecoder(req.Body)
	decoder.DisallowUnknownFields()
	var input analysisRequest
	err := decoder.Decode(&input)
	if err == nil {
		var extra any
		err = decoder.Decode(&extra)
		if err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("expected a single object")
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			sendError(w, 413, "analysis request is too large")
			return
		}
		sendError(w, 400, "send one JSON object with trace and config")
		return
	}
	report, err := simulate(input.Config, input.Trace)
	if err != nil {
		sendError(w, 400, err.Error())
		return
	}
	sendJSON(w, 200, report)
}

func handler() http.Handler {
	assets := map[string]struct{ file, media string }{
		"/":          {"index.html", "text/html; charset=utf-8"},
		"/style.css": {"style.css", "text/css; charset=utf-8"},
		"/app.js":    {"app.js", "text/javascript; charset=utf-8"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/analyze", analyzeHTTP)
	mux.HandleFunc("GET /api/sample", func(w http.ResponseWriter, req *http.Request) {
		result, err := example(req.URL.Query().Get("name"))
		if err != nil {
			sendError(w, 400, err.Error())
			return
		}
		sendJSON(w, 200, result)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		asset, found := assets[req.URL.Path]
		if !found {
			http.NotFound(w, req)
			return
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		content, err := web.ReadFile("web/" + asset.file)
		if err != nil {
			http.Error(w, "asset unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", asset.media)
		_, _ = w.Write(content)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, req)
	})
}

func parseFlags(args []string, flags *flag.FlagSet) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return nil
}

func run(args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("use serve, sample, analyze or sweep (run with -help for usage)")
	}
	switch args[0] {
	case "-h", "-help", "--help":
		fmt.Fprintln(output, "Usage: cacheatlas serve [-port 8197] | sample [-name conflict] | analyze -trace FILE [-sets 4 -ways 1 -line 16]")
		fmt.Fprintln(output, "       cacheatlas sweep -trace FILE [-lines 4 -line 16]")
		return nil
	case "serve":
		flags := flag.NewFlagSet("serve", flag.ContinueOnError)
		port := flags.Int("port", 8197, "loopback port")
		if err := parseFlags(args[1:], flags); err != nil {
			return err
		}
		if *port < 1 || *port > 65535 {
			return errors.New("port must be from 1 to 65535")
		}
		addr := "127.0.0.1:" + strconv.Itoa(*port)
		server := &http.Server{
			Addr: addr, Handler: handler(), ReadHeaderTimeout: 3 * time.Second,
			ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second,
			IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		}
		fmt.Fprintln(output, "CacheAtlas is available at http://"+addr)
		return server.ListenAndServe()
	case "sample":
		flags := flag.NewFlagSet("sample", flag.ContinueOnError)
		name := flags.String("name", "conflict", "conflict or stride")
		if err := parseFlags(args[1:], flags); err != nil {
			return err
		}
		entry, err := example(*name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(output, entry.Trace)
		return err
	case "analyze", "sweep":
		flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
		config := defaults
		lines := defaults.Sets * defaults.Ways
		if args[0] == "analyze" {
			flags.IntVar(&config.Sets, "sets", defaults.Sets, "power-of-two set count")
			flags.IntVar(&config.Ways, "ways", defaults.Ways, "ways per set")
		} else {
			flags.IntVar(&lines, "lines", lines, "power-of-two total cache lines")
		}
		flags.Uint64Var(&config.LineBytes, "line", defaults.LineBytes, "power-of-two bytes per line")
		traceFile := flags.String("trace", "", "path to a trace file (use - for stdin)")
		if err := parseFlags(args[1:], flags); err != nil {
			return err
		}
		if *traceFile == "" {
			return errors.New("provide a trace with -trace FILE")
		}
		source := os.Stdin
		if *traceFile != "-" {
			file, err := os.Open(*traceFile)
			if err != nil {
				return err
			}
			defer file.Close()
			source = file
		}
		body, err := io.ReadAll(io.LimitReader(source, maxTraceBytes+1))
		if err != nil {
			return err
		}
		var report any
		if args[0] == "sweep" {
			report, err = sweepAssociativity(lines, config.LineBytes, string(body))
		} else {
			report, err = simulate(config, string(body))
		}
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func main() {
	log.SetFlags(0)
	if err := run(os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		log.Fatal("CacheAtlas: ", err)
	}
}
