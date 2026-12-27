package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// Gradients through small vectors. A number has a cell with the address of its gradient;
// see gradients.go. A small vector has a list of 4 such cells, one for each lane, or 0 if
// none of them depends on the first argument. A list never changes. So taking a vector
// apart, or making one, only moves cells, and everything else follows the rules for numbers.
//
// In an archetype, the table has each lane by its address. So it has for the elements of
// an array that the first argument came with; the table then says that the array is in use,
// because its elements must not move.

// celled reports whether values of this type have a cell of their own.
func (t Type) celled() bool { return t.num() == Number || t.isVec() }

// cell pushes the cell of the last value.
func (g *generator) cell() {
	g.op("i32.const", 0)
	g.op("i32.load", adCell)
}

// vector is value for small vectors in a recording version: it sets the cells as well.
func (g *generator) vector(e Expr) {
	n := e.typ().lanes()
	switch e := e.(type) {
	case *Ident:
		g.plain(e)
		if !e.Var.Global {
			g.setCell(g.cellOf(e.Var))
			return
		}
	case *Unary:
		g.expr(e.X)
		g.callKernel("ad_neg:%d", n)
		return
	case *Binary, *Ternary, *Assign, *CharmArg, *Pass:
		g.plain(e) // the parts set them
		return
	case *ArrayLit:
		g.tapePack(e.Elems)
		return
	case *Index:
		addr := g.temp(Boolean)
		g.expr(e.X)
		g.indices(e)
		g.address(e, false)
		g.op("local.tee", addr)
		g.loadElem(e.X.typ())
		g.vecCells("ad_vfield", e.T, addr)
		g.release(Boolean, addr)
		return
	case *Member:
		if e.Flow != nil {
			g.plain(e)
			return
		}
		if e.Lanes != nil {
			g.plain(e)
			g.callKernel("ad_swizzle:%s", strings.Trim(strings.ReplaceAll(fmt.Sprint(e.Lanes), " ", ":"), "[]"))
			return
		}
		addr := g.temp(Boolean)
		g.expr(e.X)
		g.op("i32.const", g.placeOf(e))
		g.op("i32.add")
		g.op("local.tee", addr)
		g.load(e.T, 0)
		g.vecCells("ad_vfield", e.T, addr)
		g.release(Boolean, addr)
		return
	case *Call:
		switch {
		case e.Fn != nil || e.Flow != nil:
			g.plain(e)
			return
		case e.Builtin == "pack":
			g.tapePack(e.Args)
			return
		case strings.HasPrefix(e.Builtin, "lane."):
			g.plain(e)
			return
		case e.Builtin == "grid.row":
			m, i := g.temp(Boolean), g.temp(Number)
			g.expr(e.Callee.(*Member).X)
			g.op("local.tee", m)
			g.expr(e.Args[0])
			g.op("local.tee", i)
			g.callKernel("row4")
			g.op("local.get", m)
			g.op("local.get", i)
			g.callKernel("ad_row")
			g.release(Boolean, m)
			g.release(Number, i)
			return
		}
		g.plain(e)
	default:
		g.plain(e)
	}
	g.noCell()
}

// vecCells reads or stores the cells of a small vector at an address.
func (g *generator) vecCells(kernel string, t Type, addr int) {
	g.op("local.get", addr)
	g.callKernel("%s:%d", kernel, t.lanes())
}

// tapePack is pack in a recording version.
func (g *generator) tapePack(parts []Expr) {
	if len(parts) == 1 && parts[0].typ() == Number {
		g.expr(parts[0])
		g.toLanes()
		g.callKernel("ad_splat")
		return
	}
	list := g.temp(Boolean)
	g.op("i32.const", 16)
	g.call("alloc")
	g.op("local.set", list)
	g.packing(parts, func(lanes, at int) {
		g.op("local.get", list)
		g.callKernel("ad_part:%d:%d", max(lanes, 1), at)
	})
	g.op("local.get", list)
	g.callKernel("ad_packed")
	g.release(Boolean, list)
}

// tapeLanes emits an operator on small vectors, or one of them and a float4x4.
func (g *generator) tapeLanes(op string, l, r Type, left, right func()) {
	if l == Mat4 {
		left()
		right()
		g.callKernel("ad_mat_vec")
		return
	}
	x, cx := g.temp("float4"), g.temp(Boolean)
	side := func(t Type, push func()) {
		push()
		if t == Number {
			g.toLanes()
			g.callKernel("ad_splat")
		}
	}
	side(l, left)
	g.op("local.set", x)
	g.loadCell(cx)
	if r == Mat4 {
		m := g.temp(Boolean)
		right()
		g.op("local.set", m)
		g.setCell(cx)
		g.op("local.get", m)
		g.op("local.get", x)
		g.callKernel("ad_vec_mat")
		g.release(Boolean, m)
	} else {
		y := g.temp("float4")
		side(r, right)
		g.op("local.set", y)
		g.op("local.get", x)
		g.op("local.get", y)
		g.op("local.get", cx)
		g.cell()
		if op == "@" {
			g.callKernel("ad_vdot:%d", l.lanes())
		} else {
			g.callKernel("ad_lanes:%s:%d", op, max(l.lanes(), r.lanes()))
		}
		g.release("float4", y)
	}
	g.release("float4", x)
	g.release(Boolean, cx)
}

// tapeRows is for a float4x4 made of its rows.
func (g *generator) tapeRows(rows []Expr) {
	var cells []int
	for _, x := range rows {
		c := g.temp(Boolean)
		g.expr(x)
		g.loadCell(c)
		cells = append(cells, c)
	}
	g.callKernel("rows4")
	for _, c := range cells {
		g.op("local.get", c)
		g.release(Boolean, c)
	}
	g.callKernel("ad_rows")
}

// winner compares two numbers for min and max; the first wins if both are the same.
var winner = map[string]string{"min": "f64.le", "max": "f64.ge"}

func (g *generator) laneGradients(part []string) (kernel, bool) {
	node := "#" + strconv.Itoa(adCell)
	n := 0
	if len(part) > 1 {
		n, _ = strconv.Atoi(part[len(part)-1])
	}
	lanes := func(n int, body string) string { // for each lane, with its number and offset
		out := ""
		for i := range n {
			out += " " + strings.ReplaceAll(strings.ReplaceAll(body, "<i>", strconv.Itoa(i)), "<at>", strconv.Itoa(4*i))
		}
		return out
	}
	of := func(list string) string { return list + " if:i32 " + list + " i32.load <at> else #0 end" }
	value := func(v string) string { return v + " f32x4.extract_lane <i> f64.promote_f32" }
	none := node + " #0 i32.store"
	switch part[0] {
	case "ad_splat": // (vector) -> the same; its cell is that of the number it was made of
		return kernel{"v:v", "v", "c:i b:i", node + " i32.load =c c if #16 $alloc =b" + lanes(4, "b c i32.store <at>") + " " + node + " b i32.store end v"}, true
	case "ad_part": // ad_part:lanes:at (list): takes the cells of the last value
		from, count := "c", atoi(part[1])
		if count > 1 {
			from = of("c")
		}
		return kernel{"b:i", "", "c:i", node + " i32.load =c b #" + strconv.Itoa(4*n) + " + =b" + lanes(count, "b "+from+" i32.store <at>")}, true
	case "ad_packed": // (list): of the new vector
		return kernel{"b:i", "", "", node + " b #0 b i32.load b i32.load 4 | b i32.load 8 | b i32.load 12 | select i32.store"}, true
	case "ad_swizzle": // ad_swizzle:lane:lane...
		body := node + " i32.load =c c ! if return end #16 $alloc =b"
		for i, l := range part[1:] {
			body += fmt.Sprintf(" b c i32.load %d i32.store %d", 4*atoi(l), 4*i)
		}
		return kernel{"", "", "b:i c:i", body + " b $ad_packed"}, true
	case "ad_lane": // ad_lane:lane (list): that of a number in it
		return kernel{"c:i", "", "", node + " " + strings.ReplaceAll(of("c"), "<at>", strconv.Itoa(4*n)) + " i32.store"}, true
	case "ad_with": // ad_with:lane (list, cell): of a vector with another number there
		return kernel{"c:i x:i", "", "b:i", "#16 $alloc =b c if b c #16 memory.copy end b x i32.store " + strconv.Itoa(4*n) + " b $ad_packed"}, true
	case "ad_neg":
		return kernel{"v:v", "v", "c:i b:i", "v f32x4.neg =v " + node + " i32.load =c c ! if v return end #16 $alloc =b" +
			lanes(n, "c i32.load <at> f64.const 0 f64.const 0 f64.const 0 $ad_one:neg b "+node+" i32.load i32.store <at>") + " " + node + " b i32.store v"}, true
	case "ad_lanes": // ad_lanes:operator:lanes (x, y, their cells) -> the result
		return kernel{"x:v y:v cx:i cy:i", "v", "r:v b:i", "x y " + laneOps[part[1]] + " =r cx cy | ! if " + none + " r return end #16 $alloc =b" +
			lanes(n, of("cx")+" "+value("x")+" "+value("y")+" "+value("r")+" "+of("cy")+" $ad_two:"+part[1]+" b "+node+" i32.load i32.store <at>") +
			" " + node + " b i32.store r"}, true
	case "ad_each": // ad_each:function:lanes (vector): abs or sqrt
		return kernel{"v:v", "v", "c:i r:v b:i", "v f32x4." + part[1] + " =r " + node + " i32.load =c c ! if r return end #16 $alloc =b" +
			lanes(n, of("c")+" "+value("v")+" f64.const 0 "+value("r")+" $ad_one:"+part[1]+" b "+node+" i32.load i32.store <at>") + " " + node + " b i32.store r"}, true
	case "ad_pick": // ad_pick:min or max:lanes (x, y, their cells): each lane has the cell of the winner
		return kernel{"x:v y:v cx:i cy:i", "v", "b:i", node + " #0 i32.store cx cy | if #16 $alloc =b" +
			lanes(n, "b "+of("cx")+" "+of("cy")+" "+value("x")+" "+value("y")+" "+winner[part[1]]+" select i32.store <at>") + " b $ad_packed end x y f32x4." + part[1]}, true
	case "ad_best": // ad_best:min or max:lanes (vector, its cells) -> that number
		body := "v f32x4.extract_lane 0 f64.promote_f32 =r " + strings.ReplaceAll(of("c"), "<at>", "0") + " =b"
		for i := 1; i < n; i++ {
			body += strings.ReplaceAll(strings.ReplaceAll(" "+value("v")+" =x b "+of("c")+" r x "+winner[part[1]]+" select =b r x f64."+part[1]+" =r", "<i>", strconv.Itoa(i)), "<at>", strconv.Itoa(4*i))
		}
		return kernel{"v:v c:i", "f", "r:f x:f b:i", body + " " + node + " b i32.store r"}, true
	case "ad_vdot": // ad_vdot:lanes (x, y, their cells) -> x @ y
		sum := " r f32x4.extract_lane 0"
		for i := 1; i < n; i++ {
			sum += fmt.Sprintf(" r f32x4.extract_lane %d f32.add", i)
		}
		return kernel{"x:v y:v cx:i cy:i", "f", "r:v b:i", "x y f32x4.mul =r cx cy | if" +
			lanes(n, "b "+of("cx")+" "+value("x")+" "+of("cy")+" "+value("y")+" $ad_sum =b") + " end " + node + " b i32.store" + sum + " f64.promote_f32"}, true
	case "ad_sum": // (cell, cell of x, x, cell of y, y) -> that of the first number + x * y
		return kernel{"c:i cx:i x:f cy:i y:f", "i", "p:i", "cx x y f64.const 0 cy $ad_two:* " + node + " i32.load =p" +
			" c f64.const 0 f64.const 0 f64.const 0 p $ad_two:+ " + node + " i32.load"}, true
	case "ad_mat_vec", "ad_vec_mat": // (matrix, vector) -> matrix @ vector, or the other way around
		body := "m v $mat_vec =r "
		row, column := 16, 4
		if part[0] == "ad_vec_mat" {
			body = "v m $vec_mat =r "
			row, column = 4, 16
		}
		body += node + " i32.load =c m $ad_on c | ! if " + none + " r return end #16 $alloc =b"
		for i := range 4 {
			body += " #0 =s"
			for k := range 4 {
				body += fmt.Sprintf(" m m .data #%d + :p $ad_elem:2 s %s i32.load p f32.load f64.promote_f32 %s v f32x4.extract_lane %d f64.promote_f32 $ad_sum =s",
					row*i+column*k, node, strings.ReplaceAll(of("c"), "<at>", strconv.Itoa(4*k)), k)
			}
			body += fmt.Sprintf(" b s i32.store %d", 4*i)
		}
		return kernel{"m:i v:v", "v", "r:v c:i b:i s:i p:i", body + " " + node + " b i32.store r"}, true
	case "ad_row": // (float4x4, row)
		return kernel{"m:i i:f", "", "b:i p:i", "m $ad_on ! if " + none + " return end #16 $alloc =b m .data i i32.trunc_sat_f64_u #4 << + =p" +
			lanes(4, "m p #<at> + $ad_elem:2 b "+node+" i32.load i32.store <at>") + " " + node + " b i32.store"}, true
	case "ad_rows": // (float4x4, the cells of its rows) -> the same float4x4
		body := "a b | c | d | ! if m return end #64 $alloc =k"
		for i, r := range []string{"a", "b", "c", "d"} {
			body += fmt.Sprintf(" %s if k #%d + %s #16 memory.copy end", r, 16*i, r)
		}
		return kernel{"m:i a:i b:i c:i d:i", "i", "k:i", body + " #" + g.adKind("back_rows") + " m #0 #0 #0 f64.const 0 f64.const 0 k $ad_push m #1 $ad_put m"}, true
	case "back_rows":
		return kernel{"r:i", "", "g:i k:i i:i c:i", "r i32.load 8 $ad_val =g g #3 < if return end @g r i32.load 40 =k" +
			count("i", "#16", "k i #2 << + i32.load =c c if c c f64.load g .data i #2 << + f32.load f64.promote_f32 f64.add f64.store end")}, true
	case "ad_vfield": // ad_vfield:lanes (address of a small vector)
		return kernel{"p:i", "", "b:i", node + " #0 i32.store" + " p $ad_seen:" + strconv.Itoa(n) + " ! if return end #16 $alloc =b" +
			lanes(n, "b p #<at> + $ad_val i32.store <at>") + " " + node + " b i32.store"}, true
	case "ad_seen": // ad_seen:lanes (address of a small vector) -> whether a lane has a cell
		return kernel{"p:i", "i", "", lanes(n, "p #<at> + $ad_val") + strings.Repeat(" |", n-1)}, true
	case "ad_vstore": // the same, after storing one there
		return kernel{"p:i", "", "c:i", node + " i32.load =c c p $ad_seen:" + strconv.Itoa(n) + " | if" + lanes(n, "p #<at> + "+of("c")+" $ad_put") + " end"}, true

	// ---- The first argument ----

	case "ad_begin": // ad_begin:lanes (address, or 0; where the gradient goes) -> the list of its cells
		return kernel{"p:i to:i", "i", "o:i b:i", "#32 $alloc =o #16 $alloc =b" + lanes(n, "b o #<at> #1 << + i32.store <at> p if p #<at> + b i32.load <at> $ad_put end") +
			" #" + g.adKind("back_out:"+strconv.Itoa(n)) + " o to #0 #0 f64.const 0 f64.const 0 #0 $ad_push b"}, true
	case "back_out": // the last thing that happens: the gradient becomes floats
		return kernel{"r:i", "", "o:i to:i", "r i32.load 8 =o r i32.load 12 =to" + lanes(n, "to o #<at> #1 << + f64.load f32.demote_f64 f32.store <at>")}, true
	}
	return kernel{}, false
}
