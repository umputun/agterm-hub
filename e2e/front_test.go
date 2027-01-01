//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// faster are the changes of the page under test: it saves a draft sooner, counts its rounds and starts one when a test
// waits for something. The page has no code for that itself.
var faster = [][2]string{
	{"DRAFT_MS = 300,", "DRAFT_MS = 20,"},
	// before anything that asks as the page loads
	{"SENT_MS = 2500;", `SENT_MS = 600000;
  window.later = setTimeout;
  window.frame = requestAnimationFrame;
  window.rounds = 0;
  {
    const ask = window.fetch, drop = clearTimeout;
    // what the page waits for: its requests by path, but those of the regular rounds, which go on all the time, and its
    // timers that end in a moment, such as a draft's
    const asks = new Map(), sends = new Set(), soon = new Map();
    let asked = 0, sent = 0, seen = 0, touched = false, regular = false;
    // the state requests whose answers the page has, by their addresses
    window.had = new Set();
    window.setTimeout = (run, ms = 0, ...args) => {
      if (ms > 40) return window.later(run, ms, ...args);
      const id = window.later(() => { try { run(...args); } finally { soon.delete(id); } }, ms);
      soon.set(id, ms);
      return id;
    };
    window.clearTimeout = (id) => { soon.delete(id); drop(id); };
    window.fetch = async (...args) => {
      const counts = !regular, path = new URL(args[0], location).pathname;
      if (counts) asks.set(path, (asks.get(path) ?? 0) + 1);
      if (args[1]?.method === 'POST') sends.add(path);
      sent++;
      // an open prompt is read again in each round
      asked += counts && path !== '/api/task';
      const once = path === '/api/state' && crypto.randomUUID();
      const over = () => {
        if (once) window.had.add(once);
        if (counts && asks.get(path) > 1) asks.set(path, asks.get(path) - 1); else if (counts) asks.delete(path);
        sent--;
      };
      // the network inspector of this webkit crashes at a 304 while another answer from the same address is on its way
      if (once) args[0] += '&once=' + once;
      try {
        const res = await ask.apply(window, args);
        if (res.status === 304) { over(); return res; }
        // an answer is there with its last word, and what is drawn of it can scroll
        const read = res.json.bind(res);
        res.json = async () => { try { return await read(); } finally { over(); touched = true; } };
        return res;
      } catch (e) {
        over();
        throw e;
      }
    };
    // webkit reports a request that a reload cuts off as a page error, so nothing is sent any more and what a test does not
    // hold gets its answer
    window.halt = async () => {
      window.fetch = () => new Promise(() => {});
      for (let tries = 20; tries-- && sent;) await new Promise((done) => window.later(done, 10));
    };
    for (const type of ['keydown', 'pointerdown', 'input', 'wheel', 'paste']) addEventListener(type, () => { touched = true; }, true);
    // both give what the page still waits for in the end, nothing when it is ready. What a test holds back is not waited for
    const answers = (held) => {
      const open = [...asks.keys()], res = open.filter((path) => !held.includes(path));
      // an answer goes on in a timer without a time
      if ([...soon.values()].includes(0)) res.push('what an answer leads to');
      // the page takes no press until the round after a change has ended
      if (busy && !held.includes('/api/state') && !open.some((path) => held.includes(path) && sends.has(path))) res.push('the end of a change');
      return res;
    };
    const until = async (ms, left) => {
      for (const end = performance.now() + ms; ;) {
        const res = left();
        if (!res.length) return res;
        await new Promise((done) => window.frame(done));
        if (performance.now() > end) return res;
      }
    };
    // a draft that waits for its time is left waiting, as a user who types fast does
    window.takes = (held, ms) => until(ms, () => answers(held));
    window.quiet = (held, ms, stirred) => {
      touched ||= stirred;
      return until(ms, () => {
        const res = answers(held);
        if (soon.size) res.push('a timer');
        if (res.length) return res;
        // a scroll is told with a frame, and what it leads to can ask again
        if (touched || seen !== asked) res.push('a frame');
        touched = false;
        seen = asked;
        return res;
      });
    };
    // what is asked for by the time run returns is of a regular round
    window.regularly = (run) => { regular = true; try { return run(); } finally { regular = false; } };
  }`},
	{"(async function loop() { await poll(); setTimeout(loop, POLL_MS); })();", `
  {
    let runs = null, wanted = false, ended = 0;
    const one = async () => {
      wanted = false;
      await window.regularly(poll);
      runs = null;
      ended = performance.now();
      window.rounds++;
      if (wanted) round();
    };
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
	// settles waits until the open pages have sent what they are about to
	settles func()

	mu     sync.Mutex
	target *url.URL
	head   string                          // put at the start of the page
	stands map[string]http.HandlerFunc     // by path, in place of the server
	edit   map[string]func(map[string]any) // by path, what changes in a reply of the server
	held   map[string]chan struct{}        // by path, closed once they may go on
	waits  map[string]int                  // how many are held
	late   map[string]int                  // how many a handler of a test keeps waiting
	sent   []request
}

func newFront(t *testing.T) *front {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	f := &front{base: "http://" + listener.Addr().String() + "/", conns: &http.Transport{MaxIdleConnsPerHost: 8, DisableCompression: true},
		stands: map[string]http.HandlerFunc{}, edit: map[string]func(map[string]any){}, held: map[string]chan struct{}{}, waits: map[string]int{}, late: map[string]int{}}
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
		// the page left while its server ended. A load of the page itself fails at once, where a cut one would be waited for
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			if r.URL.Path == "/" {
				panic(http.ErrAbortHandler)
			}
			broken(w, r)
		},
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
	f.dawdle(r)
	if stands != nil {
		stands(w, r)
		return
	}
	f.pass.ServeHTTP(w, r)
}

// dawdle keeps a request or its answer for a random time up to -late, as a busy machine does.
func (f *front) dawdle(r *http.Request) {
	if *late > 0 && r.URL.Path != "/" {
		time.Sleep(rand.N(*late)) //nolint:gosec // no secret
	}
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
	f.dawdle(res.Request)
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

// heldBack are the paths a test keeps from their answers.
func (f *front) heldBack() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.AppendSeq(slices.AppendSeq([]string{}, maps.Keys(f.held)), maps.Keys(f.late))
}

// delays says that a handler of a test keeps a request to a path waiting, until what it returns is called.
func (f *front) delays(path string) (over func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.late[path]++
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.late[path]--
		if f.late[path] == 0 {
			delete(f.late, path)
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
	f.settles()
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

// broken cuts a reply after its headers. macOS sends a GET again that is cut before them, and macOS 26 can lose it then, so
// the page waits for it for good.
func broken(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "2")
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	panic(http.ErrAbortHandler)
}
