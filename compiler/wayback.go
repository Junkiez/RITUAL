package compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The program's part of backward.go. In the recording version of a ritual, a chant that ran on
// the card leaves one record, with what the second shader needs: its words, and the cells of
// the inputs and totals. On the way back, the kernel "back_chant" gives the shader the gradients
// that there are so far, and adds what comes back.
//
// Whether the card or the processor did the chant, the lists that it has read must not change
// afterwards. So a program works with both or with none.

type wayBack struct {
	sh      *script
	id      int   // of the chant
	at      int   // where its words are
	cells   []int // where those of the inputs are, and then those of the totals; 0 if the shader does not know it
	sums    []int
	news    []int // for each gradient, where the new cells of a list are into which something goes; see ad_renew
	size    int   // of all that
	tracked int   // the local that says whether anything depends on the first argument
}

// goBack prepares for a chant that may go to the card, after the usual shader has got its words.
func (g *generator) goBack(sh *script, ready int) *wayBack {
	back := sh.learns
	more := 0
	w := &wayBack{sh: sh, tracked: g.temp(Boolean)}
	for _, in := range back.inputs {
		at := 0
		if in.on != 0 {
			more++
			at = 4 * more
		}
		w.cells = append(w.cells, at)
	}
	for _, t := range sh.totals {
		at := 0
		if back.back.seedOf(t.key) != nil {
			more++
			at = 4 * more
		}
		w.sums = append(w.sums, at)
	}
	for _, gr := range back.back.grads {
		at := 0
		if gr.saves() {
			more++
			at = 4 * more
		}
		w.news = append(w.news, at)
	}
	w.id, _, w.at = g.blockFor(back, 4*more)
	for _, list := range [][]int{w.cells, w.sums, w.news} {
		for i, at := range list {
			if at != 0 {
				list[i] = w.at + 4*back.words + at - 4
			}
		}
	}
	w.size = 4 * (back.words + more)
	if sh.over != nil {
		back.over.get = sh.over.get
	}
	g.fillBlock(back, w.at, ready, w, true)

	any := 0
	or := func() {
		if any++; any > 1 {
			g.op("i32.or")
		}
	}
	for _, at := range w.cells {
		if at != 0 {
			g.op("i32.const", 0)
			g.op("i32.load", at)
			or()
		}
	}
	for _, gr := range back.back.grads {
		g.listOf(w, gr.of)
		if gr.of.elem == Float {
			g.callKernel("ad_on")
		} else if gr.lanes > 0 {
			g.callKernel("ad_some_in:%s", g.spotsOf(gr))
		} else {
			g.callKernel("ad_some:%d:%d", gr.of.elem.shift(), gr.of.elem.lanes())
		}
		or()
	}
	if any == 0 {
		g.op("i32.const", 0)
	}
	g.op("local.set", w.tracked)
	for _, l := range back.lists { // the host puts the number of its copy there
		if l.old != 0 {
			g.op("i32.const", 0)
			g.op("local.get", w.tracked)
			g.op("i32.store", w.at+4*l.old)
		}
	}
	g.op("local.get", ready)
	g.op("if")
	for _, gr := range back.back.grads {
		switch {
		case !gr.of.enters || gr.lanes > 0:
		case gr.of.elem == Float:
			g.listOf(w, gr.of)
			g.op("local.get", w.tracked)
			g.callKernel("ad_enters")
		default:
			g.listOf(w, gr.of)
			g.callKernel("ad_free")
		}
	}
	g.op("end")
	return w
}

// saves reports whether the program has to note cells for the way back; see ad_renew.
func (gr *grad) saves() bool {
	return gr.of.enters && gr.of.elem != Float || slices.ContainsFunc(gr.fields, func(f fieldCell) bool { return f.kept })
}

func (b *backward) seedOf(key string) *seed {
	for _, s := range b.seeds {
		if s.key == key {
			return s
		}
	}
	return nil
}

// listOf pushes a list of the chant.
func (g *generator) listOf(w *wayBack, l *listing) {
	g.op("i32.const", 0)
	g.op("i32.load", w.at+4*l.word)
}

// record follows a chant that the card has done. The totals get their cells.
func (g *generator) record(w *wayBack) {
	for i, t := range w.sh.totals {
		if at := w.sums[i]; at != 0 {
			g.op("i32.const", 0)
			g.op("local.get", w.tracked)
			g.op("if", valI32)
			g.callKernel("ad_sums:%d", w.sh.learns.back.seedOf(t.key).lanes)
			g.op("else")
			g.op("i32.const", 0)
			g.op("end")
			g.op("i32.store", at)
		}
	}
	g.op("local.get", w.tracked)
	g.op("if")
	for _, l := range w.sh.learns.lists {
		if l.moves {
			g.op("i32.const", 0)
			g.listOf(w, l)
			g.callKernel("ad_same")
			g.op("i32.store", w.at+4*l.word)
		}
	}
	for i, gr := range w.sh.learns.back.grads {
		if at := w.news[i]; at != 0 {
			g.op("i32.const", 0)
			g.listOf(w, gr.of)
			g.callKernel("ad_renew:%s", g.spotsOf(gr))
			g.op("i32.store", at)
		}
	}
	g.backs = append(g.backs, w)
	g.op("i32.const", w.at)
	g.op("i32.const", w.size)
	g.callKernel("ad_chant:%d", len(g.backs)-1)
	g.op("end")
}

// stay follows a chant, wherever it ran: what it has read has to stay as it is.
func (g *generator) stay(w *wayBack) {
	g.op("local.get", w.tracked)
	g.op("if")
	for _, gr := range w.sh.learns.back.grads {
		if gr.of.enters || gr.lanes > 0 {
			continue
		}
		g.listOf(w, gr.of)
		if gr.of.elem == Float {
			g.callKernel("ad_keep")
		} else {
			g.callKernel("ad_keep_vec")
		}
	}
	g.op("end")
	g.release(Boolean, w.tracked)
}

// backKernels are those for chants.
func (g *generator) backKernels(part []string) (kernel, bool) {
	n := atoi(part[len(part)-1])
	switch part[0] {
	case "ad_some": // ad_some:shift:lanes (array of small vectors) -> whether any lane has a cell
		return kernel{"a:i", "i", "i:i", "a $ad_val ! if #0 return end" + count("i", "a .len", "a .data i #"+part[1]+" << + $ad_seen:"+part[2]+" if #1 return end") + "#0"}, true
	case "ad_some_in", "ad_renew", "back_news", "back_fields":
		return spotKernel(part), true
	case "ad_same": // (array of archetypes) -> another with the same ones
		return kernel{"a:i", "i", "c:i", "a .len $new_array:3 =c c .data a .data a .len #3 << memory.copy c"}, true
	case "picked": // picked:offset (array of archetypes) -> the words in a field of each
		return kernel{"a:i", "i", "c:i i:i", "a .len $new_array:3 =c" + count("i", "a .len", "c .data i #3 << + a .data i #3 << + i32.load i32.load "+part[1]+" i32.store") + "c"}, true
	case "ad_held": // (float4x4) -> the same if it has a gradient, or 0
		return kernel{"a:i", "i", "", "a $ad_on if a return end #0"}, true
	case "ad_free": // (array of small vectors): something goes into it, so nobody may have used it
		return kernel{"a:i", "", "", "a #1 + $ad_val if $ad_changed end"}, true
	case "back_spot": // (floats, address of one in the gradient of a float4x4): as back_part
		return kernel{"p:i q:i", "", "", "q q f32.load p #" + strconv.Itoa(inputCopies) + " $r_sum f32.demote_f64 f32.add f32.store"}, true
	case "ad_enters": // (array of floats, whether the numbers that go into it may matter)
		return kernel{"a:i on:i", "", "", "a $ad_change_in on if a $ad_val ! if a #1 $ad_put a #1 + #2 $ad_put end end"}, true
	case "ad_keep_vec": // (array of small vectors): see ad_enter_vec
		return kernel{"a:i", "", "", "a $ad_val ! if a #2 $ad_put end a #1 + #1 $ad_put"}, true
	case "ad_sums": // ad_sums:lanes -> the cell of a number, or the list of those of a small vector
		if n == 1 {
			return kernel{"", "i", "", "#8 $alloc"}, true
		}
		body := "#" + strconv.Itoa(8*n) + " $alloc =p #16 $alloc =b"
		for i := range n {
			body += fmt.Sprintf(" b p #%d + i32.store %d", 8*i, 4*i)
		}
		return kernel{"", "i", "p:i b:i", body + " b"}, true
	case "ad_chant": // ad_chant:number (words, how many bytes)
		return kernel{"at:i n:i", "", "b:i", "n $alloc =b b at n memory.copy #" + g.adKind("back_chant:"+part[1]) + " #0 b #0 #0 f64.const 0 f64.const 0 #0 $ad_push"}, true
	case "back_chant":
		return g.backChant(g.backs[n]), true
	case "back_part": // (floats, a cell): adds up what the rounds shared out
		return kernel{"p:i c:i", "", "", "c if c c f64.load p #" + strconv.Itoa(inputCopies) + " $r_sum f64.add f64.store end"}, true
	case "back_copies": // (array, how many rounds) -> how many copies of its gradient the shader gets
		return kernel{"a:i n:i", "i", "k:i", "a .len ! if #1 return end #" + strconv.Itoa(copiedSize) + " a .len i32.div_u =k n #6 >> =n k n k n i32.lt_u select =k k #1 i32.lt_u if #1 return end k #" +
			strconv.Itoa(inputCopies) + " i32.gt_u if #" + strconv.Itoa(inputCopies) + " return end k"}, true
	case "back_sum": // (gradient, copies of more, how many)
		return kernel{"v:i t:i k:i", "", "i:i", "v #3 $current t #1 $current" + count("i", "k", "v .data t .data v .len i * #2 << + v .len $add_to")}, true
	case "back_vecs": // back_vecs:shift:lanes (array of small vectors, copies of its gradient, how many)
		lanes := ""
		for i := range n {
			lanes += fmt.Sprintf(" p #%d + $ad_val =c c if c c f64.load q f32.load %d f64.promote_f32 f64.add f64.store end", 4*i, 4*i)
		}
		return kernel{"a:i g:i k:i", "", "i:i j:i p:i q:i c:i", "g #1 $current g .data =q" + count("j", "k",
			count("i", "a .len", "a .data i #"+part[1]+" << + =p"+lanes+" q #"+strconv.Itoa(1<<atoi(part[1]))+" + =q"))}, true
	}
	return kernel{}, false
}

func (g *generator) backChant(w *wayBack) kernel {
	back := w.sh.learns
	b := back.back
	if g.noList == 0 {
		g.noList = g.reserve(16)
	}
	var body strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&body, " "+format, args...) }
	in := func(at int) int { return at - w.at } // in the record
	say("r i32.load 12 =b")
	// Nothing to do if the loss does not depend on what came out.
	for i, t := range w.sh.totals {
		if at := w.sums[i]; at != 0 {
			for lane := range b.seedOf(t.key).lanes {
				cell := fmt.Sprintf("b i32.load %d", in(at))
				if b.seedOf(t.key).lanes > 1 {
					cell += fmt.Sprintf(" i32.load %d", 4*lane)
				}
				say("%s f64.load =x x f64.const 0 f64.ne on | =on", cell)
				say("b x f32.demote_f64 f32.store %d", 4*(b.seedOf(t.key).word+lane))
			}
		}
	}
	for _, gr := range b.grads {
		if gr.of.enters && gr.of.elem == Float {
			say("b i32.load %d $ad_val #2 i32.gt_u on | =on", 4*gr.of.word)
		} else if gr.of.enters {
			say("#1 =on")
		}
	}
	gone := ""
	for _, l := range back.lists {
		if l.old != 0 && gone == "" { // nobody needs the copies then
			gone = fmt.Sprintf(" #%d b #%d memory.copy #%d #1 $gpu drop", w.at, 4*back.words, w.id)
		}
	}
	say("on ! if%s return end", gone)
	params := "b:i on:i x:f c:i gi:i"
	for i, gr := range b.grads {
		a := fmt.Sprintf("a%d", i)
		v, t := fmt.Sprintf("v%d", i), fmt.Sprintf("t%d", i) // its gradient, and what the shader gets
		k := fmt.Sprintf("k%d", i)
		params += " " + a + ":i " + v + ":i " + t + ":i " + k + ":i"
		say("b i32.load %d =%s #%d =%s", 4*gr.of.word, a, g.noList, t)
		rank := strconv.Itoa(gr.of.rank)
		copies := fmt.Sprintf("%s b i32.load 4 $back_copies =%s", a, k)
		if gr.lanes > 0 || gr.of.enters && gr.of.elem != Float {
			spots, shift := g.spotsOf(gr), 2
			size := ""
			if gr.lanes > 0 {
				size = fmt.Sprintf(" #%d *", gr.lanes)
			} else {
				shift = gr.of.elem.shift()
			}
			if !gr.of.enters && gr.saves() {
				say("%s =%s %s .len %s *%s $new_array:%d =%s", copies[:strings.LastIndex(copies, " =")], k, a, k, size, shift, t)
			} else if gr.of.enters {
				say("#1 =%s %s .len%s $new_array:%d =%s %s b i32.load %d %s $back_news:%s", k, a, size, shift, t, a, in(w.news[i]), t, spots)
			} else {
				say("%s $ad_some_in:%s if %s %s .len %s *%s $new_array:%d =%s end", a, spots, copies, a, k, size, shift, t)
			}
		} else if gr.of.elem != Float {
			shift := strconv.Itoa(gr.of.elem.shift())
			say("%s $ad_some:%s:%d if %s %s .len %s * $new_array:%s =%s end", a, shift, gr.of.elem.lanes(), copies, a, k, shift, t)
		} else if gr.of.enters && gr.of.old != 0 { // rounds read it too
			say("%s $ad_into:%s =%s #1 =%s %s =%s", a, rank, v, k, v, t)
		} else if gr.of.enters { // perhaps nobody has a gradient for it
			say("%s $ad_val #2 i32.gt_u if %s $ad_into:%s =%s #1 =%s %s =%s end", a, a, rank, v, k, v, t)
		} else {
			say("%s $ad_on if %s $ad_into:%s =%s %s %s =%s #0 =on", a, a, rank, v, copies, v, t)
			for j, o := range b.grads[:i] { // the same list twice
				if o.of.elem == Float {
					say("on %s a%d == | =on", a, j)
				}
			}
			say("on %s #1 i32.gt_u | if %s .len %s * $new_array:2 =%s end end", k, a, k, t)
		}
		say("b %s i32.store %d b %s i32.store %d", k, 4*gr.on, t, 4*gr.to.word)
	}
	if b.inputs != nil {
		say("#%d $new_array:2 =gi b gi i32.store %d", b.floats*inputCopies, 4*b.inputs.word)
	}
	say("#%d b #%d memory.copy", w.at, 4*back.words)
	say("#%d #0 $gpu ! if %s $doom unreachable end", w.id, g.words("the graphics card failed on the way back of a gradient"))
	if b.inputs != nil {
		say("gi #1 $current gi .data =on")
		for i, x := range back.inputs {
			if x.on == 0 {
				continue
			}
			say("b i32.load %d =c", in(w.cells[i]))
			if x.kind == "mat4x4f" {
				say("c if c $ad_into:2 .data =c")
				for lane := range 16 {
					say("on #%d + c #%d + $back_spot", 4*inputCopies*(x.first+lane), 4*lane)
				}
				say("end")
				continue
			}
			n := cellLanes(x.kind)
			for lane := range n {
				cell := "c"
				if n > 1 {
					cell = fmt.Sprintf("c if:i32 c i32.load %d else #0 end", 4*lane)
				}
				say("on #%d + %s $back_part", 4*inputCopies*(x.first+lane), cell)
			}
		}
		say("gi $unneeded")
	}
	for i, gr := range b.grads {
		if gr.lanes > 0 || gr.of.enters && gr.of.elem != Float {
			news := "#0"
			if gr.saves() {
				news = fmt.Sprintf("b i32.load %d", in(w.news[i]))
			}
			say("k%d if a%d t%d k%d %s $back_fields:%s t%d $unneeded end", i, i, i, i, news, g.spotsOf(gr), i)
		} else if gr.of.elem != Float {
			say("k%d if a%d t%d k%d $back_vecs:%d:%d t%d $unneeded end", i, i, i, i, gr.of.elem.shift(), gr.of.elem.lanes(), i)
		} else if !gr.of.enters {
			say("k%d #0 != t%d v%d != & if v%d t%d k%d $back_sum t%d $unneeded end", i, i, i, i, i, i, i)
		}
	}
	return kernel{"r:i", "", params, body.String()[1:]}
}

// spotsOf describes where the floats of a list have their cells, and where its gradient has them
// on the card, for spotKernel: how the elements are found, how many bytes each has in the
// gradient, and for each float where it is in both, and what to do; see there.
func (g *generator) spotsOf(gr *grad) string {
	var spots []string
	add := func(from, to, lanes, what int) {
		for i := range lanes {
			spots = append(spots, itoa(from+4*i)+"."+itoa(to+4*i)+"."+itoa(what))
		}
	}
	if gr.lanes == 0 {
		shift := gr.of.elem.shift()
		add(0, 0, gr.of.elem.lanes(), spotEnters)
		return itoa(shift) + ":" + itoa(1<<shift) + ":" + strings.Join(spots, ",")
	}
	for _, f := range gr.fields {
		what, lanes, from := 0, f.lanes, 0
		if f.index >= 0 {
			from = g.fieldAt(gr.of.elem, f.index)
		}
		switch {
		case f.enters:
			what = spotEnters
		case f.kept:
			what = spotKept
		}
		if lanes == 16 {
			what, lanes = what+spotMatrix, 1
		}
		if f.index < 0 {
			what = spotItself
		}
		add(from, 4*f.at, lanes, what)
	}
	return "in:" + itoa(4*gr.lanes) + ":" + strings.Join(spots, ",")
}

// What spotsOf says about a place.
const (
	spotEnters = 1 // something goes into it
	spotKept   = 2 // it changes elsewhere, so its cell has to be noted
	spotMatrix = 4 // a float4x4 is there, perhaps with one of the others; it has a gradient of its own
	spotItself = 8 // the element is a float4x4
)

// spotKernel is for a list of small vectors into which something goes, or of archetypes or
// float4x4.
//
//   - ad_some_in (list) -> whether anything there has a cell
//   - ad_renew (list) -> new cells for all into which something goes, and then those from before,
//     also of those that change elsewhere
//   - back_news (list, the result of ad_renew, gradient): what the new cells have goes to the card
//   - back_fields (list, gradient, copies, the result of ad_renew): what comes back goes to the
//     cells from before, and to those that did not change
func spotKernel(part []string) kernel {
	element := "a .data i #3 << + i32.load =p"
	if part[1] != "in" {
		element = "a .data i #" + part[1] + " << + =p"
	}
	news, olds := 0, 0
	each := func(say func(from, to string, what int) string) string {
		out := element
		for _, x := range strings.Split(part[3], ",") {
			f := strings.Split(x, ".")
			out += " " + say(f[0], f[1], atoi(f[2]))
		}
		return out
	}
	matrix := func(from string, what int) string {
		if what == spotItself {
			return "p"
		}
		return "p i32.load " + from
	}
	each(func(_, _ string, what int) string {
		news += what & spotEnters
		if what&(spotEnters|spotKept) != 0 {
			olds++
		}
		return ""
	})
	switch part[0] {
	case "ad_some_in":
		return kernel{"a:i", "i", "i:i p:i", count("i", "a .len", each(func(from, _ string, what int) string {
			if what >= spotMatrix {
				return matrix(from, what) + " $ad_on if #1 return end"
			}
			return "p #" + from + " + $ad_val if #1 return end"
		}))[1:] + "#0"}
	case "ad_renew":
		mark := ""
		if part[1] != "in" {
			mark = "a $ad_val ! if a #2 $ad_put end "
		}
		return kernel{"a:i", "i", "i:i p:i o:i c:i q:i", mark + "a .len #" + itoa(8*news+4*olds) + " * $alloc =o o =c o a .len #" + itoa(8*news) + " * + =q" +
			count("i", "a .len", each(func(from, _ string, what int) string {
				if what&(spotEnters|spotKept) == 0 {
					return ""
				}
				if what&spotMatrix != 0 {
					return "q " + matrix(from, what) + " i32.store q #4 + =q"
				}
				out := "q p #" + from + " + $ad_val i32.store q #4 + =q"
				if what&spotEnters != 0 {
					out += " p #" + from + " + c $ad_put c #8 + =c"
				}
				return out
			})) + "o"}
	case "back_news":
		return kernel{"a:i c:i t:i", "", "i:i q:i", "t .data =q" + count("i", "a .len", strings.TrimPrefix(each(func(_, to string, what int) string {
			if what&spotEnters == 0 {
				return ""
			}
			return "q c f64.load f32.demote_f64 f32.store " + to + " c #8 + =c"
		}), element)+" q #"+part[2]+" + =q")}
	}
	return kernel{"a:i t:i k:i o:i", "", "i:i j:i p:i q:i c:i s:i", "t #1 $current t .data =q" + count("j", "k",
		"o a .len #"+itoa(8*news)+" * + =s"+count("i", "a .len", each(func(from, to string, what int) string {
			get := "p #" + from + " + $ad_val =c"
			if what&spotMatrix != 0 {
				get = matrix(from, what) + " =c"
			}
			if what == spotItself {
				get = "p =c"
			}
			if what&(spotEnters|spotKept) != 0 {
				get = "s i32.load =c s #4 + =s"
			}
			if what >= spotMatrix {
				get += " c $ad_on if c $ad_into:2 .data =c"
				for i := range 16 {
					get += fmt.Sprintf(" c c f32.load %d q f32.load %d f32.add f32.store %d", 4*i, atoi(to)+4*i, 4*i)
				}
				return get + " end"
			}
			return get + " c if c c f64.load q f32.load " + to + " f64.promote_f32 f64.add f64.store end"
		})+" q #"+part[2]+" + =q"))}
}
