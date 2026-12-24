// webdemo serves two gooey pages to an ordinary browser: a status board
// and an order form. The pages are markup, their values and commands live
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
	"net"
	"net/http"

	gooeygrpc "github.com/WonderForgeLabs/gooey/grpc"
	"github.com/WonderForgeLabs/gooey/grpc/web"
	"github.com/WonderForgeLabs/gooey/serve"
)

//go:embed *.gooey
var pages embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:7790", "bind address. There is NO LOGIN: a non-loopback address lets anyone in")
	flag.Parse()

	surfaces := map[string]map[string]any{"board": board(), "order": order()}
	resolve := func(_ context.Context, id string) (serve.Surface, serve.Config, error) {
		values, ok := surfaces[id]
		if !ok {
			return serve.Surface{}, serve.Config{}, gooeygrpc.ErrSurfaceNotFound
		}
		markup, err := pages.ReadFile(id + ".gooey")
		return serve.Surface{ID: id, Kind: serve.KindPage, Version: 1, Markup: markup, Values: values},
			serve.Config{OnCommand: command}, err
	}
	anyone := func(context.Context, string) error { return nil }
	srv := gooeygrpc.NewServeServer(resolve, anyone)
	defer srv.Close()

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

func board() map[string]any {
	return map[string]any{
		"Summary": "1 thing needs a look",
		"CPU":     34,
		"Memory":  71,
		"Disks": []map[string]any{
			{"ID": "fast", "Name": "fast", "Used": 42, "Detail": "390 of 928 GiB, healthy"},
			{"ID": "archive", "Name": "archive", "Used": 88, "Detail": "12.8 of 14.5 TiB, healthy"},
		},
		"Services": []map[string]any{
			{"ID": "web", "Name": "storefront/web", "Ready": "3/3", "Note": ""},
			{"ID": "db", "Name": "storefront/database", "Ready": "1/1", "Note": ""},
			{"ID": "mail", "Name": "storefront/mail", "Ready": "0/1", "Note": "restarting, 14 times"},
		},
		"Read": "Read at 09:41:07",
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
