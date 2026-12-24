// webdemo serves two gooey pages to an ordinary browser: a status board
// that changes by itself, and an order form. The pages are markup, their values and commands live
// in this process, and the browser draws the controls itself.
//
//	cd grpc && go run ./cmd/webdemo -addr 127.0.0.1:7790
//
// Then open http://127.0.0.1:7790/board/ or http://127.0.0.1:7790/order/.
//
// It has no login. A real host puts its own login check in front of each
// page's handler, and an authorize that knows who is asking.
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"time"

	gooeygrpc "github.com/WonderForgeLabs/gooey/grpc"
	"github.com/WonderForgeLabs/gooey/grpc/web"
	"github.com/WonderForgeLabs/gooey/serve"
)

//go:embed *.gooey
var pages embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:7790", "bind address. There is NO LOGIN: a non-loopback address lets anyone in")
	every := flag.Duration("every", 3*time.Second, "how often the board's readings change")
	flag.Parse()

	resolve := func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		var values map[string]any
		switch id {
		case "board":
			values = board(time.Now())
		case "order":
			values = order()
		default:
			return serve.Surface{}, serve.Config{}, gooeygrpc.ErrSurfaceNotFound
		}
		markup, err := pages.ReadFile(id + ".gooey")
		return serve.Surface{ID: id, Kind: serve.KindPage, Version: 1, Markup: markup, Values: values},
			serve.Config{OnCommand: command}, err
	}
	anyone := func(context.Context, string) error { return nil }
	srv := gooeygrpc.NewServeServer(resolve, anyone)
	defer srv.Close()

	// The host's own loop: it reads what it watches, and gives every open
	// board the new values. Nobody has to touch the page.
	go func() {
		for now := range time.Tick(*every) {
			if err := srv.SetValues("board", board(now)); err != nil {
				log.Print(err)
			}
		}
	}()

	mux := http.NewServeMux()
	mux.Handle("/board/", http.StripPrefix("/board", web.Handler(srv, web.Page{Surface: "board", Title: "Status board"})))
	mux.Handle("/order/", http.StripPrefix("/order", web.Handler(srv, web.Page{Surface: "order", Title: "Order"})))
	mux.Handle("GET /{$}", http.RedirectHandler("/board/", http.StatusFound))
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("open http://%[1]s/board/ or http://%[1]s/order/\n", ln.Addr())
	log.Fatal(http.Serve(ln, mux))
}

func command(surface, name string, args []string) error {
	log.Printf("%s: command %s %q", surface, name, args)
	return nil
}

// board is a reading at now. Its numbers are made up: they move with the
// clock.
func board(now time.Time) map[string]any {
	wave := func(period float64) float64 {
		return math.Sin(2 * math.Pi * float64(now.UnixMilli()) / 1000 / period)
	}
	summary, ready, note := "Everything is running", "1/1", ""
	if now.Second()%30 < 15 {
		summary, ready, note = "1 thing needs a look", "0/1", "restarting, 14 times"
	}
	return map[string]any{
		"Summary": summary,
		"CPU":     45 + int(30*wave(47)),
		"Memory":  70 + int(6*wave(113)),
		"Disks": []map[string]any{
			{"ID": "fast", "Name": "fast", "Used": 42, "Detail": "390 of 928 GiB, healthy"},
			{"ID": "archive", "Name": "archive", "Used": 88, "Detail": "12.8 of 14.5 TiB, healthy"},
		},
		"Services": []map[string]any{
			{"ID": "web", "Name": "storefront/web", "Ready": "3/3", "Note": ""},
			{"ID": "db", "Name": "storefront/database", "Ready": "1/1", "Note": ""},
			{"ID": "mail", "Name": "storefront/mail", "Ready": ready, "Note": note},
		},
		"Read": "Read at " + now.Format("15:04:05.0"),
	}
}

func order() map[string]any {
	return map[string]any{
		"Name": "", "Size": 1, "Gift": false, "Express": true, "Extra": 0,
		"Extras": []map[string]any{
			{"ID": "none", "Text": "Nothing else"},
			{"ID": "stand", "Text": "A stand"},
			{"ID": "case", "Text": "A travel case"},
		},
	}
}
