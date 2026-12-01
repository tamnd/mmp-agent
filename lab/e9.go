package lab

import (
	"errors"
	"fmt"
	"math/big"
	"math/bits"
	"math/rand/v2"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// Experiment E9 runs the toric MMP with scaling on random projective simplicial toric varieties of dimension 3 and 4 (spec 13.4).
//
// A fan is drawn as the normal fan of a random polytope P = {m : <m, v_i> >= -h_i}, with random primitive vectors v_i and random heights h_i > 0. When the v_i span R^n positively and the heights are general, P is a simple polytope, its normal fan is a complete simplicial fan, and the divisor H = sum h_i D_i is ample, so the fan is projective. The vectors v_i that are not normals of facets of P are not rays of the fan, and the run drops them.
//
// The program is the K-MMP with scaling of H (Reid 1983; Matsuki, Chapter 14; Cox, Little and Schenck, Section 15.4). On a complete simplicial fan the classes of curves are the linear relations sum b_i v_i = 0 among the rays, with D_i . b = b_i, and the cone of curves is spanned by the relations of the walls, the cones of dimension n - 1. So K = -sum D_i has K . b = -sum b_i, and H . b = sum h_i b_i. At each model the threshold is t = max (-K . b) / (H . b) over the walls with K . b < 0, K + tH is nef, and the step contracts an extremal ray R with (K + tH) . R = 0. Let alpha be the rays where the relation of R is negative and beta the rays where it is positive. When alpha is empty the contraction is a Mori fibre space, with fibres of dimension |beta| - 1, and the run ends. Otherwise each wall of class R lies in the cones (alpha + beta + gamma) - rho, rho in beta, for one set gamma of the other rays, and the step replaces them by the cones (alpha + beta + gamma) - rho, rho in alpha. With |alpha| = 1 this is a divisorial contraction, which removes the ray of alpha. With |alpha| >= 2 it is a flip of type (|alpha|, |beta|).

// The limits keep a run inside the budget of spec 13.6 on one machine.
const (
	e9MaxRuns   = 100000
	e9MaxRays   = 16   // the rays are the bits of a uint32, and C(16, 4) subsets is small
	e9MaxCoord  = 10   // so that the determinants fit in int64 with room to spare
	e9MaxHeight = 1000 // the heights are drawn from 1 to e9MaxHeight
	e9MaxSteps  = 200  // a run with more steps does not end, which contradicts the termination of toric flips
	e9MaxTries  = 100000
)

// E9Inputs are the inputs of experiment E9.
type E9Inputs struct {
	Dimension int    `yaml:"dimension" json:"dimension"`                     // 3 or 4
	Family    string `yaml:"family,omitempty" json:"family,omitempty"`       // random; empty is random
	Runs      int    `yaml:"runs" json:"runs"`                               // the number of fans
	Seed      uint64 `yaml:"seed" json:"seed"`                               // run i draws its fan from the PCG generator of (seed, i)
	Rays      int    `yaml:"rays" json:"rays"`                               // a fan draws from dimension + 1 to rays vectors
	MaxCoord  int    `yaml:"max_coord" json:"max_coord"`                     // the coordinates of a vector are in [-max_coord, max_coord]
	ListRuns  int    `yaml:"list_runs,omitempty" json:"list_runs,omitempty"` // runs.json lists the runs 0 to list_runs - 1 in full; 0 is all
}

func (in E9Inputs) listRuns() int {
	if in.ListRuns == 0 {
		return in.Runs
	}
	return in.ListRuns
}

func (in E9Inputs) check() error {
	switch {
	case in.Family == "lists":
		return errors.New("E9: the family lists needs the toric lists of spec 13.2 as data in the content repository, with their licences checked, and mmp does not read them yet; use the family random")
	case in.Family != "" && in.Family != "random":
		return fmt.Errorf("E9: the family is %q, but mmp runs only the family random", in.Family)
	case in.Dimension != 3 && in.Dimension != 4:
		return fmt.Errorf("E9: the dimension is %d, but mmp runs only the dimensions 3 and 4", in.Dimension)
	case in.Runs < 1 || in.Runs > e9MaxRuns:
		return fmt.Errorf("E9: runs is %d, but it must be between 1 and %d", in.Runs, e9MaxRuns)
	case in.Rays < in.Dimension+1 || in.Rays > e9MaxRays:
		return fmt.Errorf("E9: rays is %d, but it must be between dimension + 1 and %d", in.Rays, e9MaxRays)
	case in.MaxCoord < 1 || in.MaxCoord > e9MaxCoord:
		return fmt.Errorf("E9: max_coord is %d, but it must be between 1 and %d", in.MaxCoord, e9MaxCoord)
	case in.ListRuns < 0 || in.ListRuns > in.Runs:
		return fmt.Errorf("E9: list_runs is %d, but it must be between 0 and runs", in.ListRuns)
	}
	return nil
}

// E9Model is one model of a run: a complete simplicial fan and an ample divisor on it.
type E9Model struct {
	Rays   []int    `json:"rays"`   // the labels of the rays, indices into the rays of the run
	Cones  [][]int  `json:"cones"`  // the maximal cones, by labels
	Picard int      `json:"picard"` // the number of rays minus the dimension
	Ample  []string `json:"ample"`  // the coefficients of an ample divisor, in the order of Rays; the run checks that it is positive on the curve of each wall
}

// E9Step is one step of a run, from a model to the next.
type E9Step struct {
	Kind        string     `json:"kind"`            // divisorial or flip
	T           string     `json:"t"`               // the threshold of the scaling: K + tH is nef and zero on the contracted ray
	Relation    [][2]int64 `json:"relation"`        // the class of the contracted ray: the primitive relation sum b_i v_i = 0, as pairs (label, b_i), positive on beta
	Alpha       []int      `json:"alpha"`           // the labels where the relation is negative
	Beta        []int      `json:"beta"`            // the labels where the relation is positive
	Type        [2]int     `json:"type"`            // (|alpha|, |beta|)
	Exceptional int        `json:"exceptional_dim"` // n - |alpha|: the dimension of the locus covered by the curves of the ray
	Centre      int        `json:"centre_dim"`      // n - |beta|: the dimension of the flipped locus of a flip, or of the centre of a divisorial contraction, in the next model
	Base        [][]int    `json:"base"`            // the cones of the base of the contraction that are not cones of the model: alpha + beta + gamma for each gamma
	Ties        int        `json:"ties,omitempty"`  // the classes other than R on which K + tH is zero
	BaseWitness bool       `json:"base_witness"`    // K + tH is zero only on R, so it is the pullback of an ample divisor of the base, and the base is projective
}

// E9End is how a run ends.
type E9End struct {
	Kind     string     `json:"kind"` // Mori fibre space; minimal model or no end contradict the theory
	T        string     `json:"t,omitempty"`
	Relation [][2]int64 `json:"relation,omitempty"` // the class of the ray of the Mori fibre space
	Beta     []int      `json:"beta,omitempty"`
	Fibre    int        `json:"fibre_dim"` // |beta| - 1
	Base     int        `json:"base_dim"`  // n - fibre_dim
	Picard   int        `json:"picard"`    // the Picard number of the last model
	Ties     int        `json:"ties,omitempty"`
}

// E9Run is one run: a fan, the models and the steps of its toric MMP with scaling, and the end. A run is a list of fans (spec 13.5).
type E9Run struct {
	Run     int       `json:"run"`
	Tries   int       `json:"tries"`             // the fans drawn for this run; only the last is complete
	Vectors [][]int64 `json:"vectors,omitempty"` // the rays of the first model, by label
	Heights []int64   `json:"heights,omitempty"` // the coefficients of H, by label
	Models  []E9Model `json:"models,omitempty"`
	Steps   []E9Step  `json:"steps"`
	End     E9End     `json:"end"`
	Fails   []string  `json:"fails,omitempty"` // the checks that failed
	picard0 int
	noAmple int
}

// E9Stats are the counts of a run of E9.
type E9Stats struct {
	Runs        int            `json:"runs"`
	Drawn       int            `json:"fans_drawn"` // with the fans that were not complete or not simplicial
	Steps       int            `json:"steps"`
	Divisorial  int            `json:"divisorial"`
	Flips       int            `json:"flips"`
	Ties        int            `json:"ties"`          // the steps where K + tH is zero on a class other than R, and the ends where several classes reach the threshold
	BaseWitness int            `json:"base_witness"`  // the steps where K + tH is zero only on the walls of R
	NoAmple     int            `json:"no_ample"`      // the models after a step with no checked ample divisor (1 + e) K + tH
	Lengths     []int          `json:"lengths"`       // Lengths[k] is the number of runs with k steps
	FlipsByRun  []int          `json:"flips_per_run"` // FlipsByRun[k] is the number of runs with k flips
	StepTypes   map[string]int `json:"step_types"`    // "flip (2,2)", "divisorial (1,3)"
	Ends        map[string]int `json:"ends"`          // "fibre 1, base 2"
	Picard      []int          `json:"start_picard"`  // Picard[k] is the number of runs whose first model has Picard number k
	Failed      int            `json:"failed_runs"`
}

// E9Result is the result of a run of E9.
type E9Result struct {
	Inputs E9Inputs
	Runs   []E9Run // the runs 0 to list_runs - 1
	Stats  E9Stats
	Fails  []string // "run i: ...", for each failed check
	Hand   []HandCase
}

// Mismatches is the number of failed runs and hand cases.
func (r E9Result) Mismatches() int {
	n := r.Stats.Failed
	for _, h := range r.Hand {
		if !h.Found || h.Want != h.Got {
			n++
		}
	}
	return n
}

// Gaps is the number of the kinds of steps, divisorial contraction and flip, with no example in the run.
func (r E9Result) Gaps() int {
	n := 0
	if r.Stats.Divisorial == 0 {
		n++
	}
	if r.Stats.Flips == 0 {
		n++
	}
	return n
}

// tvec is a lattice vector of dimension at most 4.
type tvec [4]int64

// trel is a linear relation among the rays, by label.
type trel [e9MaxRays]int64

// tfan is a complete simplicial fan: the rays and the maximal cones are bit sets of labels.
type tfan struct {
	n     int
	vec   []tvec // by label, for every label of the run
	rays  uint32
	cones []uint32
}

// e9Wall is a cone of dimension n - 1 and its two maximal cones c[i] = tau + v[i].
type e9Wall struct {
	tau uint32
	c   [2]uint32
	v   [2]int
	b   trel // the primitive relation of the wall, positive on v[0] and v[1]
}

func labels(m uint32) []int {
	var out []int
	for m != 0 {
		i := bits.TrailingZeros32(m)
		out = append(out, i)
		m &^= 1 << i
	}
	return out
}

func popcount(m uint32) int { return bits.OnesCount32(m) }

// det returns the determinant of the n by n matrix whose rows are rows[0..n-1], for n <= 4.
func det(n int, rows *[4]tvec) int64 {
	m := rows
	minor3 := func(r [3]int, c [3]int) int64 {
		return m[r[0]][c[0]]*(m[r[1]][c[1]]*m[r[2]][c[2]]-m[r[1]][c[2]]*m[r[2]][c[1]]) -
			m[r[0]][c[1]]*(m[r[1]][c[0]]*m[r[2]][c[2]]-m[r[1]][c[2]]*m[r[2]][c[0]]) +
			m[r[0]][c[2]]*(m[r[1]][c[0]]*m[r[2]][c[1]]-m[r[1]][c[1]]*m[r[2]][c[0]])
	}
	switch n {
	case 1:
		return m[0][0]
	case 2:
		return m[0][0]*m[1][1] - m[0][1]*m[1][0]
	case 3:
		return minor3([3]int{0, 1, 2}, [3]int{0, 1, 2})
	}
	return m[0][0]*minor3([3]int{1, 2, 3}, [3]int{1, 2, 3}) - m[0][1]*minor3([3]int{1, 2, 3}, [3]int{0, 2, 3}) +
		m[0][2]*minor3([3]int{1, 2, 3}, [3]int{0, 1, 3}) - m[0][3]*minor3([3]int{1, 2, 3}, [3]int{0, 1, 2})
}

// rowsOf returns the vectors of the labels of a cone, in the order of the labels.
func (f *tfan) rowsOf(c uint32) (rows [4]tvec, ls []int) {
	ls = labels(c)
	for i, l := range ls {
		rows[i] = f.vec[l]
	}
	return rows, ls
}

// coords writes p = sum (num_j / d) rows[j] by Cramer's rule.
func coords(n int, rows [4]tvec, p tvec) (num [4]int64, d int64) {
	d = det(n, &rows)
	for j := range n {
		r := rows
		r[j] = p
		num[j] = det(n, &r)
	}
	return num, d
}

func sign(x int64) int {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

func gcd64(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// fanOfHeights returns the maximal cones of the normal fan of P = {m : <m, v_i> >= -h_i}: the sets S of n independent vectors whose vertex m_S, with <m_S, v_j> = -h_j on S, satisfies <m_S, v_k> > -h_k for each other k. A vertex where more than n inequalities are tight gives no cone, so a fan that is not simplicial comes out incomplete.
func fanOfHeights(n int, vec []tvec, h []int64) []uint32 {
	k := len(vec)
	var cones []uint32
	var rec func(start int, c uint32, size int)
	rec = func(start int, c uint32, size int) {
		if size == n {
			rows, ls := (&tfan{n: n, vec: vec}).rowsOf(c)
			d := det(n, &rows)
			if d == 0 {
				return
			}
			// m_S = num / d, with num_i the determinant with the column i replaced by -h_S.
			var num [4]int64
			for i := range n {
				r := rows
				for j, l := range ls {
					r[j][i] = -h[l]
				}
				num[i] = det(n, &r)
			}
			for o := range k {
				if c&(1<<o) != 0 {
					continue
				}
				x := h[o] * d
				for i := range n {
					x += num[i] * vec[o][i]
				}
				if sign(x) != sign(d) {
					return
				}
			}
			cones = append(cones, c)
			return
		}
		for i := start; i < k; i++ {
			rec(i+1, c|1<<i, size+1)
		}
	}
	rec(0, 0, 0)
	return cones
}

// e9Points are the points where check counts the cones; they are far from the walls of the small fans of the run.
var e9Points = map[int][]tvec{
	3: {{7919, -6563, 4507}, {-1021, 3011, -2027}, {101, 103, -5003}, {-4999, -3, 2}},
	4: {{7919, -6563, 4507, 997}, {-1021, 3011, -2027, -409}, {101, 103, -5003, 7}, {-4999, -3, 2, 1201}},
}

// check checks that the cones form a complete simplicial fan, and returns its walls with their relations. Each cone must have n independent rays; each cone of dimension n - 1 must lie in exactly two maximal cones, on opposite sides of it; and a point off the walls must lie in exactly one maximal cone. The first two make the cones a closed pseudo-manifold that covers a neighbourhood of each wall once, and the third makes the cover of the sphere of degree one, so the cones cover R^n once.
func (f *tfan) check() ([]e9Wall, error) {
	n := f.n
	var used uint32
	byTau := map[uint32][]int{} // tau -> indices of cones
	for i, c := range f.cones {
		if popcount(c) != n || c&^f.rays != 0 {
			return nil, fmt.Errorf("the cone %v does not have %d rays of the fan", labels(c), n)
		}
		rows, _ := f.rowsOf(c)
		if det(n, &rows) == 0 {
			return nil, fmt.Errorf("the rays of the cone %v are dependent", labels(c))
		}
		used |= c
		for _, l := range labels(c) {
			byTau[c&^(1<<l)] = append(byTau[c&^(1<<l)], i)
		}
	}
	if used != f.rays {
		return nil, fmt.Errorf("the rays %v are in no cone", labels(f.rays&^used))
	}
	taus := make([]uint32, 0, len(byTau))
	for t := range byTau {
		taus = append(taus, t)
	}
	sort.Slice(taus, func(i, j int) bool { return taus[i] < taus[j] })
	walls := make([]e9Wall, 0, len(taus))
	for _, tau := range taus {
		cs := byTau[tau]
		if len(cs) != 2 {
			return nil, fmt.Errorf("the wall %v lies in %d maximal cones", labels(tau), len(cs))
		}
		w := e9Wall{tau: tau, c: [2]uint32{f.cones[cs[0]], f.cones[cs[1]]}}
		w.v[0] = bits.TrailingZeros32(w.c[0] &^ tau)
		w.v[1] = bits.TrailingZeros32(w.c[1] &^ tau)
		rows, ls := f.rowsOf(w.c[0])
		num, d := coords(n, rows, f.vec[w.v[1]])
		// d v' - sum num_j s_j = 0, with the sign that makes the coefficient of v' positive.
		s := int64(sign(d))
		w.b[w.v[1]] = d * s
		for j, l := range ls {
			w.b[l] -= num[j] * s
		}
		if w.b[w.v[0]] <= 0 {
			return nil, fmt.Errorf("the cones %v and %v are on the same side of their wall", labels(w.c[0]), labels(w.c[1]))
		}
		var g int64
		for _, x := range w.b {
			g = gcd64(g, x)
		}
		for i := range w.b {
			w.b[i] /= g
		}
		walls = append(walls, w)
	}
	tested := 0
	for _, p := range e9Points[n] {
		inside, boundary := 0, false
		for _, c := range f.cones {
			rows, _ := f.rowsOf(c)
			num, d := coords(n, rows, p)
			pos, zero := 0, 0
			for j := range n {
				switch sign(num[j]) * sign(d) {
				case 1:
					pos++
				case 0:
					zero++
				}
			}
			if pos == n {
				inside++
			} else if pos+zero == n {
				boundary = true
			}
		}
		if boundary {
			continue
		}
		tested++
		if inside != 1 {
			return nil, fmt.Errorf("the point %v lies in %d maximal cones", p[:n], inside)
		}
	}
	if tested == 0 {
		return nil, errors.New("each test point lies on a wall")
	}
	return walls, nil
}

func (b *trel) sum() int64 {
	var s int64
	for _, x := range b {
		s += x
	}
	return s
}

func (b *trel) dot(h []int64) int64 {
	var s int64
	for i, x := range b {
		if x != 0 {
			s += x * h[i]
		}
	}
	return s
}

// signs returns the labels where b is negative and positive.
func (b *trel) signs() (alpha, beta uint32) {
	for i, x := range b {
		switch {
		case x < 0:
			alpha |= 1 << i
		case x > 0:
			beta |= 1 << i
		}
	}
	return alpha, beta
}

func (b *trel) pairs() [][2]int64 {
	var out [][2]int64
	for i, x := range b {
		if x != 0 {
			out = append(out, [2]int64{int64(i), x})
		}
	}
	return out
}

func (b *trel) less(c *trel) bool {
	for i := range b {
		if b[i] != c[i] {
			return b[i] < c[i]
		}
	}
	return false
}

// nefValue returns (K + tH) . b = t (H . b) - sum b.
func nefValue(t *big.Rat, b *trel, h []int64) *big.Rat {
	v := new(big.Rat).Mul(t, new(big.Rat).SetInt64(b.dot(h)))
	return v.Sub(v, new(big.Rat).SetInt64(b.sum()))
}

func (f *tfan) model(ample []*big.Rat) E9Model {
	m := E9Model{Rays: labels(f.rays), Picard: popcount(f.rays) - f.n}
	for _, c := range f.cones {
		m.Cones = append(m.Cones, labels(c))
	}
	sort.Slice(m.Cones, func(i, j int) bool { return less(m.Cones[i], m.Cones[j]) })
	for _, l := range m.Rays {
		m.Ample = append(m.Ample, ample[l].RatString())
	}
	return m
}

// ampleOf checks that the divisor with the coefficients a, by label, is positive on the curve of each wall, which makes it ample on a complete simplicial fan (Cox, Little and Schenck, Theorem 6.4.9).
func ampleOf(a []*big.Rat, walls []e9Wall) bool {
	for _, w := range walls {
		s := new(big.Rat)
		for i, x := range w.b {
			if x != 0 {
				s.Add(s, new(big.Rat).Mul(a[i], new(big.Rat).SetInt64(x)))
			}
		}
		if s.Sign() <= 0 {
			return false
		}
	}
	return true
}

// choose returns the threshold and the class of the next ray of the program: the largest (-K . b) / (H . b) over the walls with K . b < 0, and among the classes that reach it, the largest (A . b) / (H . b) for the second divisor a, then the smallest relation. The tied classes span a face of the cone of curves, and a linear fraction with a positive denominator is largest on that face at an extremal ray, so the chosen class is extremal when a is general. It returns nil when K is nef.
func choose(walls []e9Wall, h, a []int64) (t *big.Rat, r *trel, ties int) {
	classes := map[trel]bool{}
	for i := range walls {
		b := &walls[i].b
		s := b.sum()
		if s <= 0 {
			continue // K . b = -s >= 0
		}
		hb := b.dot(h)
		if hb <= 0 {
			return nil, b, -1 // K + tH is not nef for the last t; the caller reports it
		}
		q := big.NewRat(s, hb)
		switch {
		case t == nil || q.Cmp(t) > 0:
			t, classes = q, map[trel]bool{*b: true}
		case q.Cmp(t) == 0:
			classes[*b] = true
		}
	}
	if t == nil {
		return nil, nil, 0
	}
	var best *trel
	var bestQ *big.Rat
	for b := range classes {
		q := big.NewRat(b.dot(a), b.dot(h))
		if best == nil || q.Cmp(bestQ) > 0 || q.Cmp(bestQ) == 0 && b.less(best) {
			bb := b
			best, bestQ = &bb, q
		}
	}
	return t, best, len(classes) - 1
}

// runMMP runs the toric MMP with scaling of H = sum h_i D_i from the fan f, with a as the second divisor of choose, and checks each step.
func runMMP(f tfan, h, a []int64) E9Run {
	var run E9Run
	fail := func(format string, args ...any) {
		run.Fails = append(run.Fails, fmt.Sprintf("step %d: ", len(run.Steps))+fmt.Sprintf(format, args...))
	}
	n := f.n
	walls, err := f.check()
	if err != nil {
		fail("the first fan: %v", err)
		run.End.Kind = "no end"
		return run
	}
	run.picard0 = popcount(f.rays) - n
	hr := make([]*big.Rat, len(f.vec))
	for i := range hr {
		hr[i] = new(big.Rat).SetInt64(h[i])
	}
	if !ampleOf(hr, walls) {
		fail("H is not positive on each wall curve of the first fan")
	}
	run.Models = append(run.Models, f.model(hr))
	var last *big.Rat
	for {
		t, r, ties := choose(walls, h, a)
		if ties < 0 {
			fail("K + tH is not nef at the last threshold: H . b <= 0 on a wall with K . b < 0")
			run.End = E9End{Kind: "no end", Picard: popcount(f.rays) - n}
			return run
		}
		if t == nil {
			fail("K is nef, but K of a complete toric variety is not pseudo-effective")
			run.End = E9End{Kind: "minimal model", Picard: popcount(f.rays) - n}
			return run
		}
		if last != nil && t.Cmp(last) > 0 {
			fail("the threshold %s is more than the last threshold %s", t.RatString(), last.RatString())
		}
		alpha, beta := r.signs()
		if alpha == 0 {
			run.End = E9End{Kind: "Mori fibre space", T: t.RatString(), Relation: r.pairs(), Beta: labels(beta), Fibre: popcount(beta) - 1, Base: n - popcount(beta) + 1, Picard: popcount(f.rays) - n, Ties: ties}
			return run
		}
		if len(run.Steps) == e9MaxSteps {
			fail("no end after %d steps", e9MaxSteps)
			run.End = E9End{Kind: "no end", Picard: popcount(f.rays) - n}
			return run
		}
		na, nb := popcount(alpha), popcount(beta)
		step := E9Step{Kind: "flip", T: t.RatString(), Relation: r.pairs(), Alpha: labels(alpha), Beta: labels(beta), Type: [2]int{na, nb}, Exceptional: n - na, Centre: n - nb}
		if na == 1 {
			step.Kind = "divisorial"
		}
		if n == 3 && na >= 2 && (na != 2 || nb != 2) {
			fail("a flip of a 3-fold has the type (2,2), but this one has (%d,%d)", na, nb)
		}
		// The walls of the class R, their sets gamma, and the cones of the base.
		inFan := map[uint32]bool{}
		for _, c := range f.cones {
			inFan[c] = true
		}
		// The face of K + tH: the classes of the walls where it is zero. Besides R it can have other K-negative classes at the same threshold, K-trivial classes, and the flipped classes of an earlier step at the same threshold, on which K is positive.
		face := map[trel]bool{}
		for _, w := range walls {
			if w.b != *r && nefValue(t, &w.b, h).Sign() == 0 {
				face[w.b] = true
			}
		}
		step.Ties = len(face)
		step.BaseWitness = len(face) == 0
		gammas := map[uint32]bool{}
		for _, w := range walls {
			if w.b != *r {
				continue
			}
			g := (w.c[0] | w.c[1]) &^ (alpha | beta)
			if popcount(g) != n+1-na-nb {
				fail("a wall of the ray has the cones %v and %v, which do not contain alpha and beta", labels(w.c[0]), labels(w.c[1]))
				continue
			}
			gammas[g] = true
		}
		gs := make([]uint32, 0, len(gammas))
		for g := range gammas {
			gs = append(gs, g)
		}
		sort.Slice(gs, func(i, j int) bool { return gs[i] < gs[j] })
		remove, add := map[uint32]bool{}, []uint32{}
		for _, g := range gs {
			all := alpha | beta | g
			step.Base = append(step.Base, labels(all))
			for _, rho := range labels(beta) {
				c := all &^ (1 << rho)
				if !inFan[c] {
					fail("the cone %v of the ray is not a cone of the fan", labels(c))
				}
				remove[c] = true
			}
			for _, rho := range labels(alpha) {
				add = append(add, all&^(1<<rho))
			}
		}
		next := tfan{n: n, vec: f.vec, rays: f.rays}
		for _, c := range f.cones {
			if !remove[c] {
				next.cones = append(next.cones, c)
			}
		}
		next.cones = append(next.cones, add...)
		sort.Slice(next.cones, func(i, j int) bool { return next.cones[i] < next.cones[j] })
		if na == 1 {
			next.rays &^= alpha
			for _, c := range next.cones {
				if c&alpha != 0 {
					fail("the divisor of the ray %v is not contracted", labels(alpha))
					break
				}
			}
		}
		nextWalls, err := next.check()
		if err != nil {
			fail("the next fan: %v", err)
			run.Steps = append(run.Steps, step)
			run.End = E9End{Kind: "no end", Picard: popcount(f.rays) - n}
			return run
		}
		// K + tH is nef on the next model; the new walls of a flip have the class -R, on which K is positive; and the next model has an ample divisor (1 + e) K + tH.
		minus := *r
		for i := range minus {
			minus[i] = -minus[i]
		}
		eps := big.NewRat(1, 1)
		ok := true
		for _, w := range nextWalls {
			v := nefValue(t, &w.b, h)
			k := -w.b.sum()
			if na >= 2 && (w.c[0]|w.c[1])&(alpha|beta) == alpha|beta && containsBoth(add, w) && w.b != minus {
				fail("a new wall %v of the flip has the class %v, not -R", labels(w.tau), w.b.pairs())
			}
			switch {
			case v.Sign() < 0:
				fail("K + tH is negative on the wall %v of the next model", labels(w.tau))
				ok = false
			case v.Sign() == 0 && k <= 0:
				ok = false // K + tH has a face larger than the flipped ray
			case v.Sign() > 0 && k < 0:
				q := new(big.Rat).Quo(v, new(big.Rat).SetInt64(-2*k))
				if q.Cmp(eps) < 0 {
					eps = q
				}
			}
		}
		amp := make([]*big.Rat, len(f.vec))
		onePlus := new(big.Rat).Add(big.NewRat(1, 1), eps)
		for i := range amp {
			amp[i] = new(big.Rat).Mul(t, new(big.Rat).SetInt64(h[i]))
			amp[i].Sub(amp[i], onePlus)
		}
		if ok && !ampleOf(amp, nextWalls) {
			ok = false
		}
		// When K + tH is zero only on R, it is the pullback of an ample divisor of the base, so on the next model it is zero only on the curves over the base: none after a divisorial contraction, the class -R after a flip, on which K is positive. Then (1 + e) K + tH is ample. With a larger face the next model can have K-trivial or K-negative classes where K + tH is zero, also after a divisorial contraction pushes a K-positive class of the face down to a K-trivial one, and the witness does not apply.
		if !ok && len(face) == 0 {
			fail("K + tH is zero only on the ray, but the next model has no ample divisor of the form (1 + e) K + tH")
		}
		if got, want := popcount(next.rays)-n, popcount(f.rays)-n-boolInt(na == 1); got != want {
			fail("the Picard number is %d after the step, want %d", got, want)
		}
		run.Steps = append(run.Steps, step)
		m := next.model(amp)
		if !ok {
			m.Ample = nil // no checked ample divisor
			run.noAmple++
		}
		run.Models = append(run.Models, m)
		f, walls, last = next, nextWalls, t
	}
}

// containsBoth says whether both maximal cones of the wall are new cones of the step.
func containsBoth(add []uint32, w e9Wall) bool {
	in := func(c uint32) bool {
		for _, a := range add {
			if a == c {
				return true
			}
		}
		return false
	}
	return in(w.c[0]) && in(w.c[1])
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func primitiveVec(v tvec, n int) bool {
	var g int64
	for i := range n {
		g = gcd64(g, v[i])
	}
	return g == 1
}

// drawFan draws a random projective simplicial fan: k vectors, with k from n + 1 to the most rays, the heights from 1 to e9MaxHeight, and the second divisor a of choose. It draws again until the fan is complete and simplicial, and it drops the vectors that are not rays.
func drawFan(in E9Inputs, rng *rand.Rand) (f tfan, h, a []int64, tries int, err error) {
	n := in.Dimension
	for tries = 1; tries <= e9MaxTries; tries++ {
		k := n + 1 + rng.IntN(in.Rays-n)
		var vec []tvec
		seen := map[tvec]bool{}
		for len(vec) < k {
			var v tvec
			for i := range n {
				v[i] = int64(rng.IntN(2*in.MaxCoord+1) - in.MaxCoord)
			}
			if !primitiveVec(v, n) || seen[v] {
				continue
			}
			seen[v] = true
			vec = append(vec, v)
		}
		hs := make([]int64, k)
		for i := range hs {
			hs[i] = int64(1 + rng.IntN(e9MaxHeight))
		}
		as := make([]int64, k)
		for i := range as {
			as[i] = int64(1 + rng.IntN(e9MaxHeight))
		}
		cones := fanOfHeights(n, vec, hs)
		var used uint32
		for _, c := range cones {
			used |= c
		}
		// Relabel the rays 0, 1, ... in the order of the draw.
		ls := labels(used)
		idx := map[int]int{}
		f = tfan{n: n}
		h, a = nil, nil
		for j, l := range ls {
			idx[l] = j
			f.vec = append(f.vec, vec[l])
			h = append(h, hs[l])
			a = append(a, as[l])
			f.rays |= 1 << j
		}
		for _, c := range cones {
			var nc uint32
			for _, l := range labels(c) {
				nc |= 1 << idx[l]
			}
			f.cones = append(f.cones, nc)
		}
		sort.Slice(f.cones, func(i, j int) bool { return f.cones[i] < f.cones[j] })
		if len(f.cones) == 0 {
			continue
		}
		if _, err := f.check(); err == nil {
			return f, h, a, tries, nil
		}
	}
	return tfan{}, nil, nil, tries, fmt.Errorf("E9: no complete fan in %d draws; raise rays or max_coord", e9MaxTries)
}

// fanOf builds the fan of the vectors and the heights, for the hand cases and the tests. It keeps the labels of the vectors, so a vector that is not a ray is an error.
func fanOf(n int, vecs [][]int64, h []int64) (tfan, error) {
	f := tfan{n: n}
	for i, v := range vecs {
		var t tvec
		copy(t[:], v)
		f.vec = append(f.vec, t)
		f.rays |= 1 << i
	}
	f.cones = fanOfHeights(n, f.vec, h)
	sort.Slice(f.cones, func(i, j int) bool { return f.cones[i] < f.cones[j] })
	_, err := f.check()
	return f, err
}

// describeRun is the steps and the end of a run in words, for the hand cases.
func describeRun(r E9Run) string {
	var parts []string
	for _, s := range r.Steps {
		parts = append(parts, fmt.Sprintf("%s (%d,%d)", s.Kind, s.Type[0], s.Type[1]))
	}
	parts = append(parts, fmt.Sprintf("%s, fibre %d, base %d", r.End.Kind, r.End.Fibre, r.End.Base))
	s := strings.Join(parts, "; ")
	if len(r.Fails) > 0 {
		s += "; fails: " + strings.Join(r.Fails, "; ")
	}
	return s
}

// e9Hand is a fan whose program is computed by hand in the comment of e9HandCases.
type e9Hand struct {
	name string
	n    int
	vecs [][]int64
	h    []int64
	want string
}

// The hand cases. With the relation b of a wall, the threshold of its class is sum b / sum h b.
//
// P^3 and P^4 have one class, e_1 + ... + e_n + v_0 = 0, so the program ends at once with a Mori fibre space over a point. So does P(1,1,1,2), with the relation v_0 + e_1 + e_2 + 2 e_3 = 0 for v_0 = (-1, -1, -2).
//
// P^1 x P^1 x P^1 with the box [-1,1] x [-2,2] x [-3,3] has the classes e_i + (-e_i) = 0 of the three rulings, with the thresholds 2/2, 2/4 and 2/6. The first ruling wins, a Mori fibre space with fibre P^1 over a surface. P^1 x P^3 with the heights 1 on the P^1 and 2 on the P^3 has the ruling, with the threshold 2/2, and the lines of P^3, with 4/8: the fibre is P^1, over a 3-fold.
//
// The blow-up of P^3 at a point has the rays e_1, e_2, e_3, v_0 = -e_1 - e_2 - e_3 and E = e_1 + e_2 + e_3. Its classes are the lines in E, e_1 + e_2 + e_3 - E = 0, the fibres of the P^1-bundle over P^2, E + v_0 = 0, and their sum, e_1 + e_2 + e_3 + v_0 = 0. With the heights (1, 1, 1, 1, 2) the thresholds are 2/(3-2) = 2, 2/3 and 4/4: the program contracts E, a divisorial contraction of type (1,3) to a point, and on P^3 the threshold is 4/4 = 1. With the heights (4, 4, 4, 1, 1) they are 2/11, 2/2 and 4/13, and the program ends at once at the P^1-bundle. The blow-up of P^4 at a point with the heights (1, 1, 1, 1, 1, 2) has the thresholds 3/2 for the lines in E and 2/3 for the fibres, so it contracts E, a divisorial contraction of type (1,4), and ends at P^4.
//
// The flip: the rays v_0 = e_1, v_1 = e_2, v_2 = e_3, v_3 = (-1, -1, -1), v_4 = (-1, -1, 0) and v_5 = (-1, 0, 1) with the heights (3, 1, 2, 1, 1, 1) give the eight cones 012, 013, 024, 034, 125, 135, 245 and 345. Their walls have nine classes; with K . b = -sum b and H . b = sum h b the thresholds are 4/7 (v_0 + v_1 + v_2 + v_3 = 0), 3/5 (v_0 + v_1 + v_4), 1/2 (v_0 - v_2 + v_5), 5/9 (2 v_0 + v_1 + v_3 + v_5), 1/2 (v_2 + v_3 - v_4), 1/2 (v_0 + v_3 - v_4 + v_5), 3/5 (v_1 + 2 v_2 + v_3 - v_5), 2/3 (v_1 + v_2 + v_4 - v_5) and 1 (v_1 - v_3 + 2 v_4 - v_5, the wall v_3 v_5). The last is the largest, with alpha = {3, 5} and beta = {1, 4}: a flip of type (2,2), which replaces the cones 135 and 345 by 134 and 145. On the flipped fan the largest threshold is 2/3, of v_1 + v_2 + v_4 = v_5: v_5 lies inside the cone 124, a divisorial contraction of type (1,3) to a point. What is left, the rays v_0, ..., v_4, has the class v_0 + v_1 + v_4 = 0 with 3/5 and alpha empty: a P^2-bundle over P^1, a Mori fibre space with fibre 2 over a curve.
var e9HandCases = []e9Hand{
	{"P^3", 3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}}, []int64{1, 1, 1, 1}, "Mori fibre space, fibre 3, base 0"},
	{"P(1,1,1,2)", 3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -2}}, []int64{1, 1, 1, 1}, "Mori fibre space, fibre 3, base 0"},
	{"P^1 x P^1 x P^1", 3, [][]int64{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}}, []int64{1, 1, 2, 2, 3, 3}, "Mori fibre space, fibre 1, base 2"},
	{"Bl_p P^3, H near the exceptional divisor", 3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}, {1, 1, 1}}, []int64{1, 1, 1, 1, 2}, "divisorial (1,3); Mori fibre space, fibre 3, base 0"},
	{"Bl_p P^3, H near the P^1-bundle", 3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}, {1, 1, 1}}, []int64{4, 4, 4, 1, 1}, "Mori fibre space, fibre 1, base 2"},
	{"a flip, then a divisorial contraction", 3, [][]int64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {-1, -1, -1}, {-1, -1, 0}, {-1, 0, 1}}, []int64{3, 1, 2, 1, 1, 1}, "flip (2,2); divisorial (1,3); Mori fibre space, fibre 2, base 1"},
	{"P^4", 4, [][]int64{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}, {-1, -1, -1, -1}}, []int64{1, 1, 1, 1, 1}, "Mori fibre space, fibre 4, base 0"},
	{"P^1 x P^3", 4, [][]int64{{1, 0, 0, 0}, {-1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}, {0, -1, -1, -1}}, []int64{1, 1, 2, 2, 2, 2}, "Mori fibre space, fibre 1, base 3"},
	{"Bl_p P^4", 4, [][]int64{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}, {-1, -1, -1, -1}, {1, 1, 1, 1}}, []int64{1, 1, 1, 1, 1, 2}, "divisorial (1,4); Mori fibre space, fibre 4, base 0"},
}

// hand runs the hand cases of the dimension.
func (r *E9Result) hand() {
	for _, c := range e9HandCases {
		if c.n != r.Inputs.Dimension {
			continue
		}
		h := HandCase{Name: c.name, Want: c.want}
		f, err := fanOf(c.n, c.vecs, c.h)
		if err != nil {
			h.Got = err.Error()
			r.Hand = append(r.Hand, h)
			continue
		}
		a := make([]int64, len(c.h))
		for i := range a {
			a[i] = int64(i + 1)
		}
		h.Got, h.Found = describeRun(runMMP(f, c.h, a)), true
		r.Hand = append(r.Hand, h)
	}
}

// RunE9 runs the toric MMP with scaling on in.Runs random fans and checks each step.
func RunE9(in E9Inputs) (E9Result, error) {
	if err := in.check(); err != nil {
		return E9Result{}, err
	}
	res := E9Result{Inputs: in}
	runs := make([]E9Run, in.Runs)
	errs := make([]error, in.Runs)
	list := in.listRuns()
	var wg sync.WaitGroup
	next := make(chan int)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				rng := rand.New(rand.NewPCG(in.Seed, uint64(i))) // #nosec G404 G115 -- a reproducible draw, not a secret; i is a run index, from 0 to runs - 1
				f, h, a, tries, err := drawFan(in, rng)
				if err != nil {
					errs[i] = err
					continue
				}
				run := runMMP(f, h, a)
				run.Run, run.Tries = i, tries
				if i < list {
					for _, v := range f.vec {
						run.Vectors = append(run.Vectors, append([]int64(nil), v[:in.Dimension]...))
					}
					run.Heights = h
				} else {
					run.Models = nil // only the listed runs keep their fans
				}
				runs[i] = run
			}
		})
	}
	for i := range in.Runs {
		next <- i
	}
	close(next)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return E9Result{}, err
		}
	}
	st := &res.Stats
	st.StepTypes, st.Ends = map[string]int{}, map[string]int{}
	grow := func(xs []int, k int) []int {
		for len(xs) <= k {
			xs = append(xs, 0)
		}
		xs[k]++
		return xs
	}
	for i, run := range runs {
		st.Runs++
		st.Drawn += run.Tries
		st.Steps += len(run.Steps)
		flips := 0
		for _, s := range run.Steps {
			if s.Kind == "flip" {
				flips++
			}
			if s.Ties > 0 {
				st.Ties++
			}
			if s.BaseWitness {
				st.BaseWitness++
			}
			st.StepTypes[fmt.Sprintf("%s (%d,%d)", s.Kind, s.Type[0], s.Type[1])]++
		}
		if run.End.Ties > 0 {
			st.Ties++
		}
		st.Flips += flips
		st.NoAmple += run.noAmple
		st.Divisorial += len(run.Steps) - flips
		st.Lengths = grow(st.Lengths, len(run.Steps))
		st.FlipsByRun = grow(st.FlipsByRun, flips)
		st.Picard = grow(st.Picard, run.picard0)
		if run.End.Kind == "Mori fibre space" {
			st.Ends[fmt.Sprintf("fibre %d, base %d", run.End.Fibre, run.End.Base)]++
		} else {
			st.Ends[run.End.Kind]++
		}
		if len(run.Fails) > 0 {
			st.Failed++
			for _, f := range run.Fails {
				res.Fails = append(res.Fails, fmt.Sprintf("run %d: %s", i, f))
			}
		}
		if i < list {
			res.Runs = append(res.Runs, run)
		}
	}
	res.hand()
	return res, nil
}

// e9Result is the one-line result of a run of E9.
func e9Result(r E9Result) string {
	st := r.Stats
	switch {
	case r.Mismatches() > 0:
		return fmt.Sprintf("mismatch: %d of %d runs fail a check of the toric MMP, and %d hand cases disagree", st.Failed, st.Runs, r.Mismatches()-st.Failed)
	case r.Gaps() > 0:
		return fmt.Sprintf("incomplete: %d runs of dimension %d agree, but they have %d divisorial contractions and %d flips, and each kind of step needs an example", st.Runs, r.Inputs.Dimension, st.Divisorial, st.Flips)
	}
	models := "each model is a projective simplicial fan with a checked ample divisor"
	if st.NoAmple > 0 {
		models = fmt.Sprintf("each model is a simplicial fan, all but %d with a checked ample divisor", st.NoAmple)
	}
	return fmt.Sprintf("agrees: in %d runs of the toric MMP with scaling in dimension %d, with %d divisorial contractions and %d flips, each step has the shape of Reid's toric Mori theory, %s, and each run ends at a Mori fibre space after at most %d steps", st.Runs, r.Inputs.Dimension, st.Divisorial, st.Flips, models, len(st.Lengths)-1)
}

func e9Summary(s *Spec, rec *Record, r E9Result) string {
	in, st := r.Inputs, r.Stats
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", rec.ID)
	fmt.Fprintf(&b, "%s\n\n", s.Question)
	fmt.Fprintf(&b, "Result: %s.\n\n", rec.Result)
	b.WriteString("## What the run does\n\n")
	fmt.Fprintf(&b, "The run draws %d random projective simplicial toric %d-folds, run i from the PCG generator of (seed %d, i). A fan is the normal fan of the polytope P = {m : <m, v_j> >= -h_j}, for k random primitive vectors v_j with coordinates in [-%d, %d], k from %d to %d, and random heights h_j from 1 to %d. When the fan is complete and simplicial, H = sum h_j D_j is ample on it; otherwise the run draws again (%d fans drawn for %d runs). The vectors that are not normals of facets of P are not rays and are dropped.\n\n", in.Runs, in.Dimension, in.Seed, in.MaxCoord, in.MaxCoord, in.Dimension+1, in.Rays, e9MaxHeight, st.Drawn, st.Runs)
	b.WriteString("Each fan runs the K-MMP with scaling of H. A class of curves is a relation sum b_j v_j = 0 among the rays, with D_j . b = b_j, so K . b = -sum b_j and H . b = sum h_j b_j, and the cone of curves is spanned by the relations of the walls. The threshold t is the largest (-K . b) / (H . b) over the walls with K . b < 0, so K + tH is nef, and the step contracts the class that reaches it. When several classes reach it, a second random divisor A picks the class with the largest (A . b) / (H . b), which is an extremal ray of the face. With alpha the rays where the relation is negative and beta those where it is positive: alpha empty is a Mori fibre space with fibres of dimension |beta| - 1, and the run ends; |alpha| = 1 is a divisorial contraction, which removes the ray of alpha; |alpha| >= 2 is a flip of type (|alpha|, |beta|). The step replaces the cones (alpha + beta + gamma) - rho, rho in beta, of each wall of the ray by the cones (alpha + beta + gamma) - rho, rho in alpha (Reid 1983).\n\n")
	b.WriteString("## The checks\n\n")
	b.WriteString("Each run checks at each model and step:\n\n")
	b.WriteString("- the fan is complete and simplicial: each cone has independent rays, each wall lies in two maximal cones on opposite sides of it, and fixed points off the walls lie in one maximal cone;\n")
	b.WriteString("- the first fan has H positive on each wall curve, so H is ample (Cox, Little and Schenck, Theorem 6.4.9), and K + tH is nef at each threshold, so the thresholds do not increase;\n")
	b.WriteString("- each wall of the contracted ray lies in the cones (alpha + beta + gamma) - rho, rho in beta, all of which are cones of the fan; when K + tH is zero on no wall of another class, it is the pullback of an ample divisor of the base, so the base is projective, and the step records base_witness;\n")
	b.WriteString("- after a divisorial contraction no cone has the ray of alpha, and the Picard number drops by one; after a flip it stays, and the new walls inside the flipped cones have the class -R, on which K is positive;\n")
	b.WriteString("- K + tH is nef on the next model, and (1 + e) K + tH, with e the smallest of 1 and the halves of (K + tH) . b / -K . b over the walls with K . b < 0, is positive on each of its wall curves, so the next model is projective; models.ample in runs.json is this divisor. When K + tH is zero only on R this divisor must be ample, and the run fails if it is not. When K + tH is zero on other classes too, as at a tie or after a flip at the same threshold, whose flipped class -R stays in the face, the divisor need not be ample, and a model where it is not lists no ample divisor;\n")
	b.WriteString("- in dimension 3 each flip has the type (2,2);\n")
	fmt.Fprintf(&b, "- each run ends at a Mori fibre space: K of a complete toric variety is not pseudo-effective, so it is never nef, and toric flips terminate, so a run has fewer than %d steps.\n\n", e9MaxSteps)
	fmt.Fprintf(&b, "Runs that fail a check: %d of %d. Steps with K + tH zero only on the walls of R, so with the base checked projective: %d of %d. Steps and ends with K + tH zero on other classes too: %d. Models with no checked ample divisor: %d.\n\n", st.Failed, st.Runs, st.BaseWitness, st.Steps, st.Ties, st.NoAmple)
	if len(r.Hand) > 0 {
		b.WriteString("The cases by hand:\n\n| fan | by hand | the run |\n|---|---|---|\n")
		for _, h := range r.Hand {
			got := "the same"
			if h.Got != h.Want {
				got = h.Got
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", h.Name, h.Want, got)
		}
		b.WriteString("\n")
	}
	b.WriteString("## The counts\n\n")
	fmt.Fprintf(&b, "%d runs, %d steps: %d divisorial contractions and %d flips.\n\n", st.Runs, st.Steps, st.Divisorial, st.Flips)
	b.WriteString("| steps | runs |\n|---|---|\n")
	for k, c := range st.Lengths {
		if c > 0 {
			fmt.Fprintf(&b, "| %d | %d |\n", k, c)
		}
	}
	b.WriteString("\n| flips | runs |\n|---|---|\n")
	for k, c := range st.FlipsByRun {
		if c > 0 {
			fmt.Fprintf(&b, "| %d | %d |\n", k, c)
		}
	}
	b.WriteString("\n| step (|alpha|,|beta|) | count |\n|---|---|\n")
	for _, k := range sortedKeys(st.StepTypes) {
		fmt.Fprintf(&b, "| %s | %d |\n", k, st.StepTypes[k])
	}
	b.WriteString("\n| end | runs |\n|---|---|\n")
	for _, k := range sortedKeys(st.Ends) {
		fmt.Fprintf(&b, "| %s | %d |\n", k, st.Ends[k])
	}
	b.WriteString("\n| Picard number of the first model | runs |\n|---|---|\n")
	for k, c := range st.Picard {
		if c > 0 {
			fmt.Fprintf(&b, "| %d | %d |\n", k, c)
		}
	}
	fmt.Fprintf(&b, "\nruns.json lists the runs 0 to %d, one on each line, with the rays, the heights, each model with its cones and its ample divisor, each step with its relation, alpha, beta and the cones of its base, and the end. stats.json has the counts.\n", len(r.Runs)-1)
	if len(r.Fails) > 0 {
		b.WriteString("\n## The checks that fail\n\n")
		for i, f := range r.Fails {
			if i == 50 {
				fmt.Fprintf(&b, "- and %d more\n", len(r.Fails)-50)
				break
			}
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	if s.Notes != "" {
		fmt.Fprintf(&b, "\n## Notes\n\n%s\n", strings.TrimSpace(s.Notes))
	}
	b.WriteString("\n## What the run does not do\n\n")
	b.WriteString("- It is a computation, not a proof. Only a certificate that Lean checks makes a theorem (spec 13.5).\n")
	b.WriteString("- It does not run the fans through the Lean toric code. Spec 13.4 asks for that when the toric cone, contraction and flip theorems are proved, so that each run becomes an F2 instance of S39 `ToricMMP` (milestone S4). The models and steps of runs.json are the data for that check: the rays, the cones, an ample divisor of each model and the base of each step, in the terms of `MinimalModel.Toric.IsToricStep`. It is still to do.\n")
	b.WriteString("- It does not compare the runs with the 3-fold MMP algorithm of Yasuda (2603.13703), which spec 13.4 asks for where both apply [U].\n")
	b.WriteString("- It draws random fans only, not the fans of the toric lists of spec 13.2 (Kasprzyk, Kreuzer-Skarke, the smooth toric Fano varieties). The family lists needs those data in the content repository, with their licences checked.\n")
	b.WriteString("- It runs the K-MMP with scaling of one ample divisor of the heights, not every toric MMP of the fan.\n")
	b.WriteString("- It runs in the mmp binary, not in a container with pinned images, and it uses no network and no other tool. The record gives the commit of mmp and the seed, so the outputs are reproducible.\n")
	return b.String()
}

func sortedKeys(m map[string]int) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
