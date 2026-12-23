// A program that uses the parts of Go that the translator has to get right. Its output must be the
// same from Go and from Vx.
package main

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type Shape interface {
	Area() float64
	Name() string
}

type Rect struct{ W, H float64 }
type Circle struct{ R float64 }

func (r *Rect) Area() float64  { return r.W * r.H }
func (r *Rect) Name() string   { return "rect" }
func (c Circle) Area() float64 { return 3 * c.R * c.R }
func (c Circle) Name() string  { return "circle" }

type Named struct {
	Shape
	label string
	pos   [3]int
}

type Kind int

const (
	KindA Kind = iota
	KindB
	KindC
)

func (k Kind) String() string {
	switch k {
	case KindA:
		return "A"
	case KindB:
		return "B"
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

type List[T any] struct {
	items []T
}

func (l *List[T]) Push(v T) { l.items = append(l.items, v) }
func (l *List[T]) All() iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		for i, v := range l.items {
			if !yield(i, v) {
				return
			}
		}
	}
}

func Map[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	return out
}

type point struct{ x, y int }

var table = map[string]int{"one": 1, "two": 2, "three": 3}
var order = sortedKeys(table)
var counter int

func sortedKeys(m map[string]int) []string {
	keys := slices.Collect(maps.Keys(m))
	sort.Strings(keys)
	return keys
}

func init() { counter = 100 }

func divmod(a, b int) (q, r int, err error) {
	defer func() { counter++ }()
	if b == 0 {
		err = errors.New("divide by zero")
		return
	}
	return a / b, a % b, nil
}

func find(l *List[string], want string) int {
	for i, s := range l.All() {
		if s == want {
			return i
		}
		if s == "skip" {
			continue
		}
		if s == "stop" {
			break
		}
	}
	return -1
}

func labels() string {
	var b strings.Builder
outer:
	for i := 0; i < 5; i++ {
		for j := range 5 {
			switch {
			case j == 3:
				continue outer
			case i == 3:
				break outer
			case (i+j)%2 == 0:
				break
			default:
				fmt.Fprintf(&b, "%d%d ", i, j)
			}
		}
	}
	return b.String()
}

func fall(n int) string {
	s := ""
	switch n {
	case 1:
		s += "one "
		fallthrough
	case 2:
		s += "two "
	case 3:
		s += "three "
		fallthrough
	default:
		s += "default "
	}
	return s
}

func describe(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case int, int64:
		return fmt.Sprintf("int %v", x)
	case string:
		return "string " + x
	case Shape:
		return "shape " + x.Name()
	case error:
		return "error " + x.Error()
	case []int:
		return fmt.Sprint("ints ", len(x))
	case fmt.Stringer:
		return "stringer " + x.String()
	}
	return "other"
}

func variadic(prefix string, n ...int) int {
	t := len(prefix)
	for _, x := range n {
		t += x
	}
	return t
}

func two() (int, string)          { return 7, "seven" }
func take(a any, s string) string { return fmt.Sprint(a, s) }

func main() {
	shapes := []Shape{&Rect{2, 3}, Circle{2}, &Named{Shape: Circle{1}, label: "n"}}
	for i, s := range shapes {
		fmt.Println(i, s.Name(), s.Area())
	}
	fmt.Println(KindB, KindC, fmt.Sprintf("%d %v %s", KindB, KindC, KindA))

	l := &List[string]{}
	for _, s := range []string{"a", "skip", "b", "stop", "c"} {
		l.Push(s)
	}
	fmt.Println(find(l, "b"), find(l, "c"))
	fmt.Println(Map([]int{1, 2, 3}, func(i int) string { return strconv.Itoa(i * i) }))

	fmt.Println(order, table["two"], len(table))
	if v, ok := table["four"]; !ok {
		fmt.Println("no four", v)
	}
	table["four"] = 4
	table["four"] += 3
	delete(table, "one")
	fmt.Println(sortedKeys(table), table["four"])

	q, r, err := divmod(17, 5)
	fmt.Println(q, r, err)
	_, _, err = divmod(1, 0)
	fmt.Println(err, counter)

	fmt.Println(labels())
	for i := range 5 {
		fmt.Print(fall(i), "| ")
	}
	fmt.Println()

	for _, v := range []any{nil, 1, int64(2), "x", &Rect{}, errors.New("e"), []int{1, 2}, KindB, 2.5} {
		fmt.Println(describe(v))
	}

	var fns []func() int
	for i := 0; i < 3; i++ {
		fns = append(fns, func() int { i += 10; return i })
	}
	for _, f := range fns {
		fmt.Print(f(), " ", f(), " ")
	}
	fmt.Println()

	pts := map[point]string{{1, 2}: "a", {3, 4}: "b"}
	fmt.Println(pts[point{3, 4}], pts[point{1, 2}], len(pts[point{9, 9}]))
	n := &Named{Shape: &Rect{1, 1}, pos: [3]int{1, 2, 3}}
	n.pos[1] += 5
	m := *n
	m.pos[0] = 42
	fmt.Println(n.pos[0], m.pos[0], n.pos[1], n.pos == m.pos, n.Area())

	s := "héllo, 世界"
	for i, c := range s {
		fmt.Print(i, ":", string(c), " ")
	}
	fmt.Println(len(s), []rune(s)[1], []byte(s)[1], strings.ToUpper(s), strings.Index(s, "世"))
	fmt.Println(strings.Split("a,b,c", ","), strings.Repeat("ab", 3), strings.TrimSpace("  x "), strings.Fields(" a b  c "))

	a := []int{5, 2, 8, 1}
	slices.Sort(a)
	b := a[1:3]
	b = append(b, 99)
	fmt.Println(a, b, len(b), cap(b))
	a[0], a[3] = a[3], a[0]
	fmt.Println(a, slices.Contains(a, 8), slices.Index(a, 2))
	sort.Slice(a, func(i, j int) bool { return a[i] > a[j] })
	fmt.Println(a, variadic("abc", a...), variadic("z"), variadic("z", 1, 2))
	fmt.Println(take(two()))

	area := (*Rect).Area
	bound := shapes[0].Area
	fmt.Println(area(&Rect{4, 5}), bound())

	var u8 uint8 = 250
	u8 += 10
	var i32 int32 = 1 << 30
	i32 *= 4
	x := 0b1011
	x &^= 2
	var shift uint = 70
	fmt.Println(u8, i32, x, x<<shift>>1, -7/2, -7%3, uint32(1<<31)>>3, -128>>3)
	fmt.Println(1.5e300*1e5, 0.1+0.2, float64(7)/2, int(shapes[1].Area()+0.99), 1e21, 1e20, 123456789.0)
	fmt.Printf("%5d|%-5s|%05d|%x|%q|%.2f|%c|%t|%8.3f|%+d\n", 42, "ab", 7, 255, "q\"\n", 3.14159, 'x', true, 2.5, 5)

	e1 := fmt.Errorf("wrap: %w", err)
	fmt.Println(e1, errors.Is(e1, err), errors.Unwrap(e1) == err)
	var np *Rect
	var iface Shape = np
	fmt.Println(np == nil, iface == nil, iface.Name())
	f64, _ := strconv.ParseFloat("1234.5678e-3", 64)
	i64, perr := strconv.Atoi("12x")
	fmt.Println(f64, i64, perr)
	func() {
		for i := range 3 {
			defer fmt.Print("defer ", i, " ")
		}
	}()
	fmt.Println(min(3, 1, 2), max(2.5, 1), min("b", "a"))
}
