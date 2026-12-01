package lab

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestE9Inputs(t *testing.T) {
	ok := E9Inputs{Dimension: 3, Runs: 10, Seed: 1, Rays: 8, MaxCoord: 2}
	for _, tc := range []struct {
		edit func(in *E9Inputs)
		want string
	}{
		{func(*E9Inputs) {}, ""},
		{func(in *E9Inputs) { in.Family = "random"; in.Dimension = 4; in.Rays = 5 }, ""},
		{func(in *E9Inputs) { in.Family = "lists" }, "toric lists"},
		{func(in *E9Inputs) { in.Family = "smooth" }, "family"},
		{func(in *E9Inputs) { in.Dimension = 2 }, "dimension"},
		{func(in *E9Inputs) { in.Runs = 0 }, "runs"},
		{func(in *E9Inputs) { in.Runs = e9MaxRuns + 1 }, "runs"},
		{func(in *E9Inputs) { in.Rays = 3 }, "rays"},
		{func(in *E9Inputs) { in.Rays = e9MaxRays + 1 }, "rays"},
		{func(in *E9Inputs) { in.MaxCoord = 0 }, "max_coord"},
		{func(in *E9Inputs) { in.MaxCoord = e9MaxCoord + 1 }, "max_coord"},
		{func(in *E9Inputs) { in.ListRuns = 11 }, "list_runs"},
	} {
		in := ok
		tc.edit(&in)
		err := in.check()
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: the error is %v, want %q", in, err, tc.want)
		}
	}
}

// Each hand case of e9HandCases, worked out in its comment, agrees with the program.
func TestE9HandCases(t *testing.T) {
	for _, n := range []int{3, 4} {
		r := E9Result{Inputs: E9Inputs{Dimension: n}}
		r.hand()
		if len(r.Hand) == 0 {
			t.Fatalf("dimension %d has no hand case", n)
		}
		for _, h := range r.Hand {
			if !h.Found || h.Got != h.Want {
				t.Errorf("%s: the run gives %q, want %q", h.Name, h.Got, h.Want)
			}
		}
	}
}

// The flip of the hand cases, step by step.
func TestE9Flip(t *testing.T) {
	c := e9HandCases[5]
	if !strings.HasPrefix(c.want, "flip") {
		t.Fatalf("the hand case is %q", c.name)
	}
	f, err := fanOf(c.n, c.vecs, c.h)
	if err != nil {
		t.Fatal(err)
	}
	run := runMMP(f, c.h, []int64{1, 2, 3, 4, 5, 6})
	if len(run.Fails) > 0 || len(run.Steps) != 2 || len(run.Models) != 3 {
		t.Fatalf("the run is %+v", run)
	}
	s := run.Steps[0]
	if s.T != "1" || !reflect.DeepEqual(s.Alpha, []int{3, 5}) || !reflect.DeepEqual(s.Beta, []int{1, 4}) || !reflect.DeepEqual(s.Relation, [][2]int64{{1, 1}, {3, -1}, {4, 2}, {5, -1}}) || !s.BaseWitness {
		t.Errorf("the flip is %+v", s)
	}
	want := [][]int{{0, 1, 2}, {0, 1, 3}, {0, 2, 4}, {0, 3, 4}, {1, 2, 5}, {1, 3, 4}, {1, 4, 5}, {2, 4, 5}}
	if got := run.Models[1].Cones; !reflect.DeepEqual(got, want) {
		t.Errorf("the flipped fan has the cones %v, want %v", got, want)
	}
	if run.Models[1].Picard != 3 || run.Models[2].Picard != 2 || len(run.Models[1].Ample) != 6 {
		t.Errorf("the models are %+v", run.Models)
	}
	if s := run.Steps[1]; s.Kind != "divisorial" || s.T != "2/3" || !reflect.DeepEqual(s.Alpha, []int{5}) {
		t.Errorf("the second step is %+v", s)
	}
	if run.End.T != "3/5" || run.End.Fibre != 2 || run.End.Base != 1 {
		t.Errorf("the end is %+v", run.End)
	}
}

// P^1 x P^1 x P^1 with all heights 1 has three rulings at the threshold 1. The second divisor A picks the ruling with the largest A . b / H . b, here the third, and the end records the two other classes.
func TestE9Tie(t *testing.T) {
	vecs := [][]int64{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}}
	h := []int64{1, 1, 1, 1, 1, 1}
	f, err := fanOf(3, vecs, h)
	if err != nil {
		t.Fatal(err)
	}
	run := runMMP(f, h, []int64{1, 2, 3, 4, 5, 6})
	if len(run.Fails) > 0 || len(run.Steps) != 0 || run.End.Ties != 2 || run.End.T != "1" || !reflect.DeepEqual(run.End.Beta, []int{4, 5}) {
		t.Errorf("the run is %+v", run)
	}
}

func TestE9FanChecks(t *testing.T) {
	p3 := [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}}
	f, err := fanOf(3, p3, []int64{1, 1, 1, 1})
	if err != nil || len(f.cones) != 4 {
		t.Fatalf("P^3 gives %v, %v", f.cones, err)
	}
	walls, err := f.check()
	if err != nil || len(walls) != 6 {
		t.Fatalf("P^3 has the walls %v, %v", walls, err)
	}
	// The vectors e_1, e_2, e_3 and -e_1 - e_2 do not span R^3 positively, so they have no complete fan.
	if _, err := fanOf(3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, 0}}, []int64{1, 1, 1, 1}); err == nil {
		t.Error("a fan that is not complete passes the check")
	}
	// With a large height the inequality of (1, 1, 1) is redundant, so it is not a ray, and fanOf, which keeps every vector, says so. drawFan drops such vectors.
	if _, err := fanOf(3, append(append([][]int64{}, p3...), []int64{1, 1, 1}), []int64{1, 1, 1, 1, 100}); err == nil || !strings.Contains(err.Error(), "in no cone") {
		t.Errorf("a vector that is not a ray gives %v", err)
	}
	for _, tc := range []struct {
		name  string
		cones []uint32
		want  string
	}{
		{"a missing cone", f.cones[1:], "maximal cones"},
		{"a cone twice", append(append([]uint32{}, f.cones...), f.cones[0]), "maximal cones"},
		{"a small cone", append([]uint32{0b0011}, f.cones[1:]...), "rays of the fan"},
	} {
		bad := tfan{n: 3, vec: f.vec, rays: f.rays, cones: tc.cones}
		if _, err := bad.check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: the error is %v, want %q", tc.name, err, tc.want)
		}
	}
	// The fan of P^3 with the vectors of P(1,1,1,2): the cones are on one side of a wall.
	q := tfan{n: 3, vec: f.vec, rays: f.rays, cones: f.cones}
	q.vec = append([]tvec(nil), f.vec...)
	q.vec[3] = tvec{1, 1, 1}
	if _, err := q.check(); err == nil {
		t.Error("a fan with the cones on one side of a wall passes the check")
	}
}

// A step is checked: H that is not ample on the first fan, and a wrong hand case, are mismatches.
func TestE9WrongPredictionIsCaught(t *testing.T) {
	vecs := [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}, {1, 1, 1}}
	f, err := fanOf(3, vecs, []int64{1, 1, 1, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	// With the coefficient 5 on E, H is negative on the lines in E, e_1 + e_2 + e_3 - E.
	run := runMMP(f, []int64{1, 1, 1, 1, 5}, []int64{1, 2, 3, 4, 5})
	if len(run.Fails) == 0 || !strings.Contains(run.Fails[0], "H is not positive") {
		t.Errorf("a divisor that is not ample gives the fails %v", run.Fails)
	}
	r := E9Result{Inputs: E9Inputs{Dimension: 3}, Stats: E9Stats{Runs: 1, Divisorial: 1, Flips: 1}, Hand: []HandCase{{Name: "P^3", Want: "divisorial (1,3)", Got: "Mori fibre space", Found: true}}}
	if r.Mismatches() != 1 || !strings.HasPrefix(e9Result(r), "mismatch") {
		t.Errorf("a wrong hand case gives %q", e9Result(r))
	}
	r = E9Result{Inputs: E9Inputs{Dimension: 3}, Stats: E9Stats{Runs: 1, Divisorial: 1}}
	if r.Gaps() != 1 || !strings.HasPrefix(e9Result(r), "incomplete") {
		t.Errorf("a run with no flip gives %q", e9Result(r))
	}
}

func TestRunE9(t *testing.T) {
	for _, n := range []int{3, 4} {
		in := E9Inputs{Dimension: n, Runs: 300, Seed: 7, Rays: 9, MaxCoord: 3, ListRuns: 5}
		r, err := RunE9(in)
		if err != nil {
			t.Fatal(err)
		}
		st := r.Stats
		if r.Mismatches() != 0 || r.Gaps() != 0 || st.Failed != 0 {
			t.Fatalf("dimension %d: %d mismatches, %d gaps: %v", n, r.Mismatches(), r.Gaps(), r.Fails)
		}
		if st.Runs != 300 || len(r.Runs) != 5 || st.Drawn < st.Runs || st.Steps != st.Divisorial+st.Flips {
			t.Errorf("dimension %d: the stats are %+v", n, st)
		}
		ends := 0
		for _, c := range st.Ends {
			ends += c
		}
		if ends != st.Runs || st.Ends["minimal model"] != 0 || st.Ends["no end"] != 0 {
			t.Errorf("dimension %d: the ends are %v", n, st.Ends)
		}
		for k := range st.StepTypes {
			if n == 3 && strings.HasPrefix(k, "flip") && k != "flip (2,2)" {
				t.Errorf("a 3-fold has a %s", k)
			}
		}
		for _, run := range r.Runs {
			if len(run.Models) != len(run.Steps)+1 || len(run.Vectors) == 0 || len(run.Heights) != len(run.Vectors) {
				t.Errorf("run %d lists %d models for %d steps", run.Run, len(run.Models), len(run.Steps))
			}
		}
		again, err := RunE9(in)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(r.Runs)
		b, _ := json.Marshal(again.Runs)
		if string(a) != string(b) || !reflect.DeepEqual(r.Stats, again.Stats) {
			t.Errorf("dimension %d: two runs with the same seed differ", n)
		}
	}
}

func TestParseSpecE9(t *testing.T) {
	s, err := ParseSpec("lab/specs/e9-toric-mmp-3.yaml", []byte(SpecE9))
	if err != nil {
		t.Fatal(err)
	}
	if in := s.E9Inputs; in.Dimension != 3 || in.Runs != 10000 || in.Seed != 1 || in.Rays != 10 || in.MaxCoord != 3 || in.ListRuns != 50 {
		t.Errorf("the inputs are %+v", in)
	}
	for _, tc := range []struct{ old, new, want string }{
		{"dimension: 3", "dimension: 5", "dimension"},
		{"  seed: 1\n", "  seed: 1\n  max_index: 60\n", "max_index"},
		{"  runs: 10000\n", "  runs: 1000\n  family: lists\n", "toric lists"},
	} {
		if _, err := ParseSpec("lab/specs/e9.yaml", []byte(strings.Replace(SpecE9, tc.old, tc.new, 1))); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: the error is %v, want %q", tc.new, err, tc.want)
		}
	}
	noInputs := strings.Replace(SpecE9, "inputs:\n  dimension: 3\n  runs: 10000\n  seed: 1\n  rays: 10\n  max_coord: 3\n  list_runs: 50\n", "", 1)
	if _, err := ParseSpec("lab/specs/e9.yaml", []byte(noInputs)); err == nil || !strings.Contains(err.Error(), "no inputs") {
		t.Errorf("a spec with no inputs gives %v", err)
	}
	for _, file := range []string{"E2", "E9"} {
		if _, text, ok := ExampleSpec(file); !ok || !strings.Contains(text, "experiment: "+file) {
			t.Errorf("ExampleSpec(%s) gives %v", file, ok)
		}
	}
	if _, _, ok := ExampleSpec("E1"); ok {
		t.Error("ExampleSpec(E1) has a spec")
	}
}

const smallSpecE9 = `name: e9-small
experiment: E9
question: Do the small runs agree?
tool: mmp
node: MM00000001
inputs: {dimension: 3, runs: 100, seed: 3, rays: 9, max_coord: 3, list_runs: 4}
outputs: [runs.json, stats.json, summary.md]
`

func TestRunSpecE9(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "lab", "specs", "e9-small.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(smallSpecE9), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSpec(path)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
	rec, err := Run(s, Options{Runs: RunsDir(path), Host: "test", ToolVersion: "dev", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Seed != 3 || rec.Mismatches != 0 || !strings.HasPrefix(rec.Result, "agrees") || len(rec.Files) != 3 {
		t.Fatalf("the record is %+v", rec)
	}
	dir := filepath.Join(RunsDir(path), rec.ID)
	data, err := os.ReadFile(filepath.Join(dir, "runs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var runs []E9Run
	if err := json.Unmarshal(data, &runs); err != nil || len(runs) != 4 || strings.Count(string(data), "\n") != 6 {
		t.Errorf("runs.json has %d runs, want 4 on one line each (%v)", len(runs), err)
	}
	var st E9Stats
	data, err = os.ReadFile(filepath.Join(dir, "stats.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &st); err != nil || st.Runs != 100 {
		t.Errorf("stats.json is %s, %v", data, err)
	}
	summary, _ := os.ReadFile(filepath.Join(dir, "summary.md"))
	for _, want := range []string{"## What the run does not do", "Lean", "Yasuda", "a flip, then a divisorial contraction"} {
		if !strings.Contains(string(summary), want) {
			t.Errorf("the summary does not have %q:\n%s", want, summary)
		}
	}
}

// Runs 1410 and 4348 of seed 1 in dimension 3 have two steps at the same threshold. In run 1410, after a flip, K + tH is still zero on the flipped class -R, on which K is positive. In run 4348 a divisorial contraction pushes such a class down to a K-trivial class of the next model, where (1 + e) K + tH is zero. The later step has no base witness, the check of the ample divisor of its next model does not apply, and nothing fails.
func TestE9SameThreshold(t *testing.T) {
	in := E9Inputs{Dimension: 3, Runs: 1, Seed: 1, Rays: 10, MaxCoord: 3}
	for _, i := range []uint64{1410, 4348} {
		f, h, a, _, err := drawFan(in, rand.New(rand.NewPCG(1, i)))
		if err != nil {
			t.Fatal(err)
		}
		run := runMMP(f, h, a)
		if len(run.Fails) > 0 {
			t.Fatalf("run %d fails: %v", i, run.Fails)
		}
		same := false
		for j := 1; j < len(run.Steps); j++ {
			if run.Steps[j].T == run.Steps[j-1].T && run.Steps[j].Ties > 0 && !run.Steps[j].BaseWitness {
				same = true
			}
		}
		if !same {
			t.Errorf("run %d has no two steps at the same threshold: %+v", i, run.Steps)
		}
	}
}
