// Command harness drives the Java server and the Go server with the same client
// packets and reports where their packets or database rows differ.
package main

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scenario is one scripted player session, run on both servers.
type Scenario struct {
	ID    string
	Group string
	Char  Char
	Run   func(*Session) `json:"-"`
	Peer  *Char          // a second player on the same channel
	// Expand makes further scenarios from what the Java server answered.
	Expand func(java *Session) []Scenario `json:"-"`
	// Alone keeps a scenario that changes the whole world apart from the others.
	Alone bool
	// Replay rebuilds a scenario that only an earlier one could make.
	Replay *Replay
}

type Result struct {
	ID, Group string
	Diffs     []Diff
	Errors    []string
	Packets   [2]int
	Trace     []string `json:",omitempty"`
	// Flaky counts differences the second run did not repeat, Baseline those logging in alone shows.
	Flaky, Baseline int
	Replay          *Replay `json:",omitempty"`
}

var (
	javaS, goS *Server
	channels   = flag.Int("channels", 10, "channels each server has")
)

func runOne(sc Scenario, servers [2]*Server, channel int, trace bool) (Result, *Session) {
	f := newFixture(sc.Char, channel)
	var f2 *Fixture
	if sc.Peer != nil {
		f2 = newFixture(*sc.Peer, channel)
	}
	res := Result{ID: sc.ID, Group: sc.Group, Replay: sc.Replay}
	var ss [2]*Session
	var dumps [2]map[string][]string
	var wg sync.WaitGroup
	var mu sync.Mutex
	fail := func(who string, err error) {
		mu.Lock()
		res.Errors = append(res.Errors, who+": "+err.Error())
		mu.Unlock()
	}
	// java-only: one server, named twice
	run := servers[:]
	if servers[0] == servers[1] {
		run = servers[:1]
	}
	for i, srv := range run {
		if err := srv.DB.seed(f); err != nil {
			fail(srv.Name, err)
			return res, nil
		}
		ss[i] = newSession(srv, f)
		if f2 != nil {
			if err := srv.DB.seed(f2); err != nil {
				fail(srv.Name, err)
				return res, nil
			}
			ss[i].Peer = newSession(srv, f2)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := ss[i]
			defer func() {
				if r := recover(); r != nil {
					fail(srv.Name, fmt.Errorf("panic: %v", r))
				}
			}()
			if p := s.Peer; p != nil {
				p.EnterWorld(false)
				if p.Err != nil {
					fail(srv.Name+" peer", p.Err)
				}
			}
			sc.Run(s)
			s.Close()
			if s.Err != nil {
				fail(srv.Name, s.Err)
			}
			d, err := srv.DB.dump(f)
			if err != nil {
				fail(srv.Name, err)
			}
			if f2 != nil {
				d2, err := srv.DB.dump(f2)
				if err != nil {
					fail(srv.Name, err)
				}
				for t, rows := range d2 {
					d["peer."+t] = rows
				}
			}
			dumps[i] = d
		}()
	}
	wg.Wait()
	if len(run) == 1 {
		ss[1], dumps[1] = ss[0], dumps[0]
	}
	res.Diffs = append(comparePackets(ss[0], ss[1]), compareDB(dumps[0], dumps[1])...)
	for i, s := range ss {
		for _, st := range s.Steps {
			res.Packets[i] += len(st.Pkts)
		}
	}
	if trace {
		for _, s := range ss {
			for _, st := range s.Steps {
				line := s.S.Name + " [" + st.Label + "]"
				if st.Closed {
					line += " CLOSED"
				}
				for _, p := range st.Pkts {
					line += "\n    " + clip(p.Norm)
				}
				res.Trace = append(res.Trace, line)
			}
		}
	}
	return res, ss[0]
}

func main() {
	jdsn := flag.String("jdb", "root@tcp(127.0.0.1:13306)/voyage", "")
	gdsn := flag.String("gdb", "root@tcp(127.0.0.1:23306)/voyage", "")
	out := flag.String("out", "results.jsonl", "")
	match := flag.String("run", ".", "regexp over scenario ids")
	workers := flag.Int("workers", 10, "")
	trace := flag.Bool("trace", false, "record full packet traces")
	limit := flag.String("per-group", "", "group=n,...: run at most n of a group, spread evenly over its list")
	jlogin := flag.String("jlogin", "127.0.0.1:18484", "the first server's login address")
	jchan := flag.Int("jchan", 17575, "the first server's first channel port")
	mode := flag.String("mode", "diff", "diff, aa (Java against Java), java-only, list")
	confirm := flag.Bool("confirm", true, "run a differing scenario again and keep only what repeats")
	javaJSON := flag.String("java", "tools/eval/.work/out/java.json", "the Java server's surface")
	scripts := flag.String("scripts", "tools/eval/.work/java/scripts", "")
	assets := flag.String("assets", os.Getenv("HOME")+"/voyage-monorepo/voyage-assets", "")
	glogin := flag.String("glogin", "127.0.0.1:28484", "the second server's login address")
	gchan := flag.Int("gchan", 27575, "the second server's first channel port")
	withAlone := flag.Bool("alone", true, "run the scenarios that change the whole world, one at a time at the end")
	resume := flag.Bool("resume", false, "add to -out, skipping what it already holds")
	from := flag.String("from", "", "results of an earlier run, to run a part of again")
	pick := flag.String("pick", "differ", "with -from: differ, clean or all")
	flag.Parse()

	jdb, err := openDB(*jdsn)
	if err != nil {
		log.Fatal(err)
	}
	gdb, err := openDB(*gdsn)
	if err != nil {
		log.Fatal(err)
	}
	// compare only the columns both databases have: an earlier release has fewer
	shareColumns(jdb, gdb)
	javaS = &Server{Name: "java", Login: *jlogin, DB: jdb}
	goS = &Server{Name: "go", Login: *glogin, DB: gdb}
	for i := 0; i < *channels; i++ {
		javaS.Channels = append(javaS.Channels, fmt.Sprintf("127.0.0.1:%d", *jchan+i))
		goS.Channels = append(goS.Channels, fmt.Sprintf("127.0.0.1:%d", *gchan+i))
	}
	// account ids must not meet those of an earlier run
	for _, d := range []*DB{jdb, gdb} {
		var m int32
		if err := d.QueryRow("SELECT COALESCE(MAX(id), 10000) FROM accounts").Scan(&m); err != nil {
			log.Fatal(err)
		}
		if m-10000 > fixtureSeq.Load() {
			fixtureSeq.Store(m - 10000)
		}
	}
	servers := [2]*Server{javaS, goS}

	loadSpec(*javaJSON, *scripts, *assets)
	re := regexp.MustCompile(*match)
	var todo, alone []Scenario
	for _, sc := range scenarios() {
		if re.MatchString(sc.ID) {
			if sc.Alone {
				alone = append(alone, sc)
			} else {
				todo = append(todo, sc)
			}
		}
	}
	if *from != "" {
		todo, alone = earlier(*from, *pick, todo, alone)
	}
	todo = sample(todo, *limit)
	if *mode == "list" {
		for _, sc := range append(todo, alone...) {
			fmt.Println(sc.ID)
		}
		return
	}
	todo = interleave(todo)
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if *resume {
		done := finished(*out)
		todo, alone = without(todo, done), without(alone, done)
		log.Printf("resuming: %d already run, %d to go", len(done), len(todo)+len(alone))
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(*out, flags, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	r := &runner{enc: json.NewEncoder(f), servers: servers, mode: *mode, confirm: *confirm, trace: *trace,
		start: time.Now(), base: map[string]*baseline{},
		fixed: *from != ""}
	r.run(todo, *workers)
	if *withAlone {
		r.run(alone, 1)
	}
	log.Printf("done: %d run, %d differ, %d with errors, %s", r.done, r.differ, r.broken, time.Since(r.start).Round(time.Second))
}

// earlier picks, from a run's results, the scenarios that differed or that agreed.
func earlier(file, pick string, todo, alone []Scenario) ([]Scenario, []Scenario) {
	f, err := os.Open(file)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	known := map[string]Scenario{}
	for _, sc := range append(append([]Scenario(nil), todo...), alone...) {
		known[sc.ID] = sc
	}
	var a, b []Scenario
	dec := json.NewDecoder(f)
	for dec.More() {
		var r Result
		if err := dec.Decode(&r); err != nil {
			log.Fatal(err)
		}
		differs := len(r.Diffs) > 0 || len(r.Errors) > 0
		if pick == "differ" && !differs || pick == "clean" && differs {
			continue
		}
		sc, ok := known[r.ID]
		if r.Replay != nil {
			sc, ok = r.Replay.scenario(), true
		}
		if !ok {
			continue
		}
		if sc.Alone {
			b = append(b, sc)
		} else {
			a = append(a, sc)
		}
	}
	return a, b
}

// interleave orders a list so that every group advances at the same pace: a run stopped
// part way has an even sample of each.
func interleave(list []Scenario) []Scenario {
	total, seen := map[string]int{}, map[string]int{}
	for _, sc := range list {
		total[sc.Group]++
	}
	at := make(map[string]float64, len(list))
	for _, sc := range list {
		at[sc.ID] = (float64(seen[sc.Group]) + 0.5) / float64(total[sc.Group])
		seen[sc.Group]++
	}
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b Scenario) int { return cmp.Compare(at[a.ID], at[b.ID]) })
	return out
}

// finished is the ids a results file holds.
func finished(path string) map[string]bool {
	done := map[string]bool{}
	data, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(data), "\n") {
		var r Result
		if json.Unmarshal([]byte(line), &r) == nil && r.ID != "" {
			done[r.ID] = true
		}
	}
	return done
}

func without(list []Scenario, done map[string]bool) []Scenario {
	return slices.DeleteFunc(slices.Clone(list), func(sc Scenario) bool { return done[sc.ID] })
}

// sample keeps at most n of each group named in limits, evenly spread over its list.
func sample(list []Scenario, limits string) []Scenario {
	limit := map[string]int{}
	for _, kv := range strings.Split(limits, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				log.Fatal(err)
			}
			limit[k] = n
		}
	}
	total, seen := map[string]int{}, map[string]int{}
	for _, sc := range list {
		total[sc.Group]++
	}
	var out []Scenario
	for _, sc := range list {
		n, capped := limit[sc.Group]
		i, t := seen[sc.Group], total[sc.Group]
		seen[sc.Group]++
		if !capped || t <= n || (i+1)*n/t > i*n/t {
			out = append(out, sc)
		}
	}
	return out
}

// baseline is what differs for a player of this kind who only logs in and out.
type baseline struct {
	once sync.Once
	db   map[string]bool
}

type runner struct {
	mu                   sync.Mutex
	enc                  *json.Encoder
	servers              [2]*Server
	mode                 string
	confirm, trace       bool
	done, differ, broken int
	start                time.Time
	base                 map[string]*baseline
	fixed                bool
}

// baselineOf removes from a result what logging in alone already does differently to the
// database; that is reported once, under the login scenarios.
func (r *runner) baselineOf(sc Scenario, channel int) map[string]bool {
	key, _ := json.Marshal([]any{sc.Char, sc.Peer})
	r.mu.Lock()
	b := r.base[string(key)]
	if b == nil {
		b = &baseline{db: map[string]bool{}}
		r.base[string(key)] = b
	}
	r.mu.Unlock()
	b.once.Do(func() {
		res, _ := runOne(Scenario{ID: "baseline", Char: sc.Char, Peer: sc.Peer, Run: func(s *Session) { s.EnterWorld(false) }},
			r.servers, channel, false)
		for _, d := range res.Diffs {
			if d.Kind == "db" {
				b.db[d.What] = true
			}
		}
	})
	return b.db
}

func (r *runner) one(sc Scenario, channel int) []Scenario {
	var res Result
	var java *Session
	switch r.mode {
	case "aa":
		res, java = runOne(sc, [2]*Server{javaS, javaS}, channel, r.trace)
	case "java-only":
		res, java = runOne(sc, [2]*Server{javaS, javaS}, channel, r.trace)
		res.Diffs = nil
	default:
		res, java = runOne(sc, r.servers, channel, r.trace)
		if r.confirm && len(res.Diffs) > 0 {
			again, _ := runOne(sc, r.servers, channel, r.trace)
			res.Flaky = len(res.Diffs)
			res.Diffs = repeated(res.Diffs, again.Diffs)
			res.Flaky -= len(res.Diffs)
			res.Errors = again.Errors
		}
	}
	if r.mode != "java-only" && sc.Group != "login" && len(res.Diffs) > 0 {
		base := r.baselineOf(sc, channel)
		var kept []Diff
		for _, d := range res.Diffs {
			if d.Kind == "db" && base[d.What] {
				res.Baseline++
				continue
			}
			kept = append(kept, d)
		}
		res.Diffs = kept
	}
	var more []Scenario
	// an earlier run's scenarios are run as they were, without making new ones
	if sc.Expand != nil && java != nil && !r.fixed {
		more = sc.Expand(java)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done++
	if len(res.Diffs) > 0 {
		r.differ++
	}
	if len(res.Errors) > 0 {
		r.broken++
	}
	_ = r.enc.Encode(res)
	if r.done%200 == 0 {
		log.Printf("%d run, %d differ, %d with errors, %s", r.done, r.differ, r.broken, time.Since(r.start).Round(time.Second))
	}
	return more
}

// run runs a list, and what it expands to, with one channel to a worker so that the
// players of two scenarios never meet.
func (r *runner) run(list []Scenario, workers int) {
	queue := append([]Scenario(nil), list...)
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	busy := 0
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mu.Lock()
			defer mu.Unlock()
			for {
				for len(queue) == 0 && busy > 0 {
					cond.Wait()
				}
				if len(queue) == 0 {
					return
				}
				sc := queue[0]
				queue = queue[1:]
				busy++
				mu.Unlock()
				more := r.one(sc, n%*channels)
				mu.Lock()
				busy--
				queue = append(queue, more...)
				cond.Broadcast()
			}
		}()
	}
	wg.Wait()
}

// repeated keeps the differences both runs showed, by where and what.
func repeated(a, b []Diff) []Diff {
	seen := map[string]bool{}
	for _, d := range b {
		seen[strings.Join([]string{d.Step, d.Kind, d.What}, "|")] = true
	}
	var out []Diff
	for _, d := range a {
		if seen[strings.Join([]string{d.Step, d.Kind, d.What}, "|")] {
			out = append(out, d)
		}
	}
	return out
}
