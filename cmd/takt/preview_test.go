package main

import (
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"takt.now/takt/internal/coord"
	"takt.now/takt/internal/model"
)

func TestPreviewFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		on   bool
		addr string
		rest []string
	}{
		{[]string{"--", "bin/dev"}, false, "", []string{"bin/dev"}},
		{[]string{"--preview", "--", "bin/dev"}, true, "", []string{"bin/dev"}},
		{[]string{"--preview", "web"}, true, "", []string{"web"}}, // a takt.yml job, never its address
		{[]string{"--preview=3000", "--", "bin/dev"}, true, "http://localhost:3000/", []string{"bin/dev"}},
	} {
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		o := defineRunFlags(fs)
		if err := fs.Parse(tc.args); err != nil || o.preview.on != tc.on || o.preview.addr != tc.addr || !slices.Equal(fs.Args(), tc.rest) {
			t.Errorf("%v: %+v %v %v", tc.args, o.preview, fs.Args(), err)
		}
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	defineRunFlags(fs)
	if err := fs.Parse([]string{"--preview=nowhere:x", "--", "bin/dev"}); err == nil {
		t.Error("an address that is none was taken")
	}
}

func TestPreviewWords(t *testing.T) {
	j := model.Job{ID: "J", TimeoutSec: coord.PreviewTimeout}
	if got, want := previewUpLine(j, coord.Preview{Status: 200}), "takt: J is up. It keeps running for up to 12h; stop it with takt cancel J"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := previewUpLine(j, coord.Preview{Status: 500}); !strings.Contains(got, "HTTP 500") {
		t.Errorf("an error page: %q", got)
	}
	if got := previewSilentLine(j, ""); !strings.Contains(got, "--preview=3000") {
		t.Errorf("nothing found: %q", got)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	if why := takenAddress(srv.URL); !strings.Contains(why, "already answers at "+srv.URL) {
		t.Errorf("a taken address: %q", why)
	}
	srv.Close()
	if why := takenAddress(srv.URL); why != "" {
		t.Errorf("a free address: %q", why)
	}
}
