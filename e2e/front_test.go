//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// faster are the changes of the page under test: it saves a draft sooner, counts its rounds and starts one when a test
// waits for something. The page has no code for that itself.
var faster = [][2]string{
	{"DRAFT_MS = 300,", "DRAFT_MS = 20,"},
	{"SENT_MS = 2500;", "SENT_MS = 1000;"},
	{"(async function loop() { await poll(); setTimeout(loop, POLL_MS); })();", `
  window.later = setTimeout;
  window.frame = requestAnimationFrame;
  window.rounds = 0;
  {
    const ask = window.fetch;
    let asking = 0, asked = 0, sent = 0;
    window.fetch = async (...args) => {
      // the rounds go on all the time, and an open prompt is read again in each of them
      const counts = !args[0].includes('/api/state');
      asking += counts;
      sent++;
      asked += counts && !args[0].includes('/api/task?');
      // the network inspector of this webkit crashes at a 304 while another answer from the same address is on its way
      if (!counts) args[0] += '&once=' + crypto.randomUUID();
      try { return await ask.apply(window, args); } finally { asking -= counts; sent--; }
    };
    // webkit reports a request that a reload cuts off as a page error, so nothing is sent any more and what a test does not
    // hold gets its answer
    window.halt = async () => {
      window.fetch = () => new Promise(() => {});
      for (let tries = 20; tries-- && sent;) await new Promise((done) => window.later(done, 10));
    };
    window.quiet = async (tries) => {
      // the page takes no press until the round after a request has ended, unless a test holds the rounds
      for (let was = -1; tries-- && (asking || busy && !window.held || asked !== was);) {
        was = asked;
        // a timer of the page itself ends after the one of the draft, however busy the page is, and a scroll is told with a frame
        await Promise.all([new Promise((done) => window.later(done, 25)), new Promise((done) => window.frame(done))]);
      }
      return tries >= 0;
    };
    let runs = null, wanted = false, ended = 0;
    const one = async () => { wanted = false; await poll(); runs = null; ended = performance.now(); window.rounds++; if (wanted) round(); };
    // never two at once: a second call waits for the one that runs
    const round = () => runs ??= one();
    window.more = async (count) => { for (const end = window.rounds + count; window.rounds < end;) await round(); };
    // one at once as a wait begins, after the one that runs, which can have asked too early, but then not in each frame, or
    // the pages of all tests keep the cpu busy
    window.nudge = (now) => {
      if (runs) wanted ||= !!now;
      else if (now || performance.now() - ended > 40) round();
    };
    (async function loop() { await round(); setTimeout(loop, POLL_MS); })();
  }`},
}

// request is what the page sent with a POST.
type request struct {
	path string
	body map[string]any
}

// front stands between the page and its server. It makes the changes of the page, and lets a test hold, answer and count
// requests, which costs nothing where a route of playwright sends each one through its driver.
type front struct {
	server *http.Server
	base   string // its address without a query
	pass   *httputil.ReverseProxy
	conns  *http.Transport

	mu     sync.Mutex
	target *url.URL
	head   string                          // put at the start of the page
	stands map[string]http.HandlerFunc     // by path, in place of the server
	edit   map[string]func(map[string]any) // by path, what changes in a reply of the server
	held   map[string]chan struct{}        // by path, closed once they may go on
	waits  map[string]int                  // how many are held
	sent   []request
}

func newFront(t *testing.T) *front {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	f := &front{base: "http://" + listener.Addr().String() + "/", conns: &http.Transport{MaxIdleConnsPerHost: 8, DisableCompression: true},
		stands: map[string]http.HandlerFunc{}, edit: map[string]func(map[string]any){}, held: map[string]chan struct{}{}, waits: map[string]int{}}
	f.pass = &httputil.ReverseProxy{Transport: f.conns, ModifyResponse: f.change, ErrorLog: nil,
		Rewrite: func(r *httputil.ProxyRequest) {
			f.mu.Lock()
			defer f.mu.Unlock()
			r.SetURL(f.target)
			r.Out.Host = r.In.Host
			if f.edit[r.In.URL.Path] != nil {
				r.Out.Header.Del("If-None-Match")
			}
		},
		// the page left while its server ended
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) },
	}
	f.server = &http.Server{Handler: f, ReadHeaderTimeout: patience}
	go func() { _ = f.server.Serve(listener) }()
	return f
}

// to leads to a server, or to the next one of the same test.
func (f *front) to(address string) error {
	target, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("read the address of the server: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.target = &url.URL{Scheme: target.Scheme, Host: target.Host}
	return nil
}

func (f *front) close() {
	f.mu.Lock()
	for path, gate := range f.held {
		close(gate)
		delete(f.held, path)
	}
	f.mu.Unlock()
	_ = f.server.Close()
	f.conns.CloseIdleConnections()
}

func (f *front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		f.note(r)
	}
	f.mu.Lock()
	gate, stands := f.held[r.URL.Path], f.stands[r.URL.Path]
	if gate != nil {
		f.waits[r.URL.Path]++
	}
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if stands != nil {
		stands(w, r)
		return
	}
	f.pass.ServeHTTP(w, r)
}

func (f *front) note(r *http.Request) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	one := request{path: r.URL.Path}
	_ = json.Unmarshal(data, &one.body) // a picture is no object
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, one)
}

// change puts the faster parts into the page as it goes through, and the edits of a test into other replies.
func (f *front) change(res *http.Response) error {
	path := res.Request.URL.Path
	f.mu.Lock()
	edit := f.edit[path]
	f.mu.Unlock()
	if res.StatusCode != http.StatusOK || path != "/" && edit == nil {
		return nil
	}
	if path != "/" {
		return edited(res, edit)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	html := string(data)
	for _, one := range faster {
		if strings.Count(html, one[0]) != 1 {
			return fmt.Errorf("the page has no single place for %q", one[0])
		}
		html = strings.Replace(html, one[0], one[1], 1)
	}
	f.mu.Lock()
	html = strings.Replace(html, "<head>", "<head>"+f.head, 1)
	f.mu.Unlock()
	replaced(res, html)
	return nil
}

func edited(res *http.Response, edit func(map[string]any)) error {
	var reply map[string]any
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		return err
	}
	_ = res.Body.Close()
	edit(reply)
	data, err := json.Marshal(reply)
	replaced(res, string(data))
	return err
}

func replaced(res *http.Response, body string) {
	res.Body = io.NopCloser(strings.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	// a page that has the edited reply would keep it once the edit is gone
	res.Header.Del("ETag")
}

// hold keeps the requests to a path until what it returns is called.
func (f *front) hold(path string) (release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	gate := make(chan struct{})
	f.held[path], f.waits[path] = gate, 0
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.held[path] == gate {
			delete(f.held, path)
			close(gate)
		}
	}
}

func (f *front) holding(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waits[path]
}

// stand has a handler answer a path in place of the server, nil for the server again.
func (f *front) stand(path string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h == nil {
		delete(f.stands, path)
		return
	}
	f.stands[path] = h
}

// edits changes each reply of the server to a path, nil for none any more. The path has to be one that replies in JSON.
func (f *front) edits(path string, edit func(reply map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edit[path] = edit
}

// themed gives the next page the colors of a theme, as agterm does before the page's own styles: background, foreground
// and the 16 of a terminal.
func (f *front) themed(colors []string) {
	var css strings.Builder
	for i, color := range colors {
		name := fmt.Sprintf("color-%d", i-2)
		if i < 2 {
			name = []string{"background", "foreground"}[i]
		}
		fmt.Fprintf(&css, "--agterm-%s: %s; ", name, color)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.head = ""
	if len(colors) > 0 {
		f.head = "<style>:where(html) { " + css.String() + "}</style>"
	}
}

// posts are the bodies the page sent to a path.
func (f *front) posts(path string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := []map[string]any{}
	for _, one := range f.sent {
		if one.path == path {
			res = append(res, one.body)
		}
	}
	return res
}

// forget has posts begin anew.
func (f *front) forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = nil
}

// answer is a reply in JSON, as the server gives one.
func answer(code int, body any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
}

// broken ends a connection without a reply.
func broken(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
