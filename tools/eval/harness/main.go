// Command harness drives the Java server and the Go server with the same client
// packets and reports where their packets or database rows differ.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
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
}

type Result struct {
	ID, Group string
	Diffs     []Diff
	Errors    []string
	Packets   [2]int
	Trace     []string `json:",omitempty"`
}

var (
	javaS, goS *Server
	channels   = flag.Int("channels", 10, "channels each server has")
)

func runOne(sc Scenario, servers [2]*Server, channel int, trace bool) Result {
	f := newFixture(sc.Char, channel)
	res := Result{ID: sc.ID, Group: sc.Group}
	var ss [2]*Session
	var dumps [2]map[string][]string
	var wg sync.WaitGroup
	var mu sync.Mutex
	fail := func(who string, err error) {
		mu.Lock()
		res.Errors = append(res.Errors, who+": "+err.Error())
		mu.Unlock()
	}
	for i, srv := range servers {
		if err := srv.DB.seed(f); err != nil {
			fail(srv.Name, err)
			return res
		}
		ss[i] = newSession(srv, f)
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := ss[i]
			defer func() {
				if r := recover(); r != nil {
					fail(srv.Name, fmt.Errorf("panic: %v", r))
				}
			}()
			sc.Run(s)
			s.Close()
			if s.Err != nil {
				fail(srv.Name, s.Err)
			}
			d, err := srv.DB.dump(f)
			if err != nil {
				fail(srv.Name, err)
			}
			dumps[i] = d
		}()
	}
	wg.Wait()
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
					line += "\n    " + clip(s.normalise(p))
				}
				res.Trace = append(res.Trace, line)
			}
		}
	}
	return res
}

func main() {
	jdsn := flag.String("jdb", "root@tcp(127.0.0.1:13306)/voyage", "")
	gdsn := flag.String("gdb", "root@tcp(127.0.0.1:23306)/voyage", "")
	out := flag.String("out", "results.jsonl", "")
	match := flag.String("run", ".", "regexp over scenario ids")
	workers := flag.Int("workers", 10, "")
	trace := flag.Bool("trace", false, "record full packet traces")
	mode := flag.String("mode", "diff", "diff, aa (Java against Java), java-only, go-only, list")
	confirm := flag.Bool("confirm", true, "run a differing scenario again and keep only what repeats")
	flag.Parse()

	jdb, err := openDB(*jdsn)
	if err != nil {
		log.Fatal(err)
	}
	gdb, err := openDB(*gdsn)
	if err != nil {
		log.Fatal(err)
	}
	javaS = &Server{Name: "java", Login: "127.0.0.1:18484", DB: jdb}
	goS = &Server{Name: "go", Login: "127.0.0.1:28484", DB: gdb}
	for i := 0; i < *channels; i++ {
		javaS.Channels = append(javaS.Channels, fmt.Sprintf("127.0.0.1:%d", 17575+i))
		goS.Channels = append(goS.Channels, fmt.Sprintf("127.0.0.1:%d", 27575+i))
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
	switch *mode {
	case "aa":
		// the same server twice: what differs here is the harness's own noise
		other := *javaS
		other.Name = "java2"
		servers = [2]*Server{javaS, &other}
	}

	re := regexp.MustCompile(*match)
	var todo []Scenario
	for _, sc := range scenarios() {
		if re.MatchString(sc.ID) {
			todo = append(todo, sc)
		}
	}
	if *mode == "list" {
		for _, sc := range todo {
			fmt.Println(sc.ID)
		}
		return
	}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	var mu sync.Mutex
	var done, differ, broken int
	start := time.Now()
	ch := make(chan Scenario)
	var wg sync.WaitGroup
	for n := 0; n < *workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// one channel to a worker: players of two scenarios never meet
			cn := n % *channels
			for sc := range ch {
				var res Result
				if *mode == "aa" {
					a := runOne(sc, [2]*Server{javaS, javaS}, cn, *trace)
					res = a
				} else {
					res = runOne(sc, servers, cn, *trace)
					if *confirm && len(res.Diffs) > 0 {
						again := runOne(sc, servers, cn, *trace)
						res.Diffs = repeated(res.Diffs, again.Diffs)
						res.Errors = again.Errors
					}
				}
				mu.Lock()
				done++
				if len(res.Diffs) > 0 {
					differ++
				}
				if len(res.Errors) > 0 {
					broken++
				}
				_ = enc.Encode(res)
				if done%100 == 0 {
					log.Printf("%d/%d run, %d differ, %d with errors, %s", done, len(todo), differ, broken, time.Since(start).Round(time.Second))
				}
				mu.Unlock()
			}
		}()
	}
	for _, sc := range todo {
		ch <- sc
	}
	close(ch)
	wg.Wait()
	log.Printf("done: %d run, %d differ, %d with errors, %s", done, differ, broken, time.Since(start).Round(time.Second))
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
