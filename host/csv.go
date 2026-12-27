package host

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// CSV: archetypes with a header, or arrays of cells without one. This does exactly
// the same as compiler/formats.js, with the same messages.

type csvRow struct {
	line  int
	cells []string
}

func badLine(line int, format string, args ...any) {
	panic(badText{fmt.Errorf("line %d%s", line, fmt.Sprintf(format, args...))})
}

func (p *Program) parseCSV(s, t, by string) (_ any, err error) {
	defer catchBad(&err)
	if isGrid(t) {
		rows, err := p.parseCSV(s, strings.Replace(t, ",", "][", 1), by)
		if err != nil {
			return nil, err
		}
		return toGrid(reflect.ValueOf(rows), t)
	}
	rows := readCSV(s, by[0], p.maxMemory)
	row := elem(t)
	out := []any{}
	if isArray(row) {
		for _, r := range rows {
			cells := make([]any, len(r.cells))
			for i, c := range r.cells {
				cells[i] = p.csvCell(c, elem(row), r.line, "cell "+strconv.Itoa(i+1))
			}
			out = append(out, cells)
		}
		return out, nil
	}
	var header []string
	if len(rows) > 0 {
		header, rows = rows[0].cells, rows[1:]
	}
	fields := p.types.Archetypes[row]
	columns := make([]int, len(fields))
	for i, f := range fields {
		at := slices.Index(header, f[0])
		if at < 0 {
			return nil, fmt.Errorf("the column '%s' is missing", f[0])
		}
		if slices.Contains(header[at+1:], f[0]) {
			return nil, fmt.Errorf("the column '%s' is there twice", f[0])
		}
		columns[i] = at
	}
	for _, r := range rows {
		if len(r.cells) != len(header) {
			badLine(r.line, ": expected %d cells, got %d", len(header), len(r.cells))
		}
		archetype := make(map[string]any, len(fields))
		for i, f := range fields {
			archetype[f[0]] = p.csvCell(r.cells[columns[i]], f[1], r.line, f[0])
		}
		out = append(out, archetype)
	}
	return out, nil
}

func (p *Program) csvCell(text, t string, line int, name string) any {
	switch t {
	case "string":
		return text
	case "number", "float", "half", "int", "byte", "tiny":
		x := parseNumber(text)
		if trimSpace(text) == "" || math.IsNaN(x) && text != "NaN" {
			badLine(line, ", %s: expected number", name)
		}
		if err := checkSmall(x, t); err != nil {
			badLine(line, ", %s: %s", name, err)
		}
		return x
	case "boolean":
		switch text {
		case "true", "TRUE", "True":
			return true
		case "false", "FALSE", "False":
			return false
		}
		badLine(line, ", %s: expected true or false", name)
	}
	if names := p.types.Glyphs[t]; !slices.Contains(names, text) {
		badLine(line, ", %s: expected one of the %s values (%s)", name, t, strings.Join(names, ", "))
	}
	return text
}

// readCSV splits a text into rows of cells, which may take "left" bytes.
func readCSV(s string, by byte, left int) []csvRow {
	var rows []csvRow
	s = strings.TrimPrefix(s, "\ufeff")
	i, line := 0, 1
	newline := func() bool {
		size := 0
		if strings.HasPrefix(s[i:], "\n") {
			size = 1
		} else if strings.HasPrefix(s[i:], "\r\n") {
			size = 2
		} else {
			return false
		}
		i += size
		line++
		return true
	}
	for i < len(s) {
		if newline() {
			continue // an empty line
		}
		row := csvRow{line: line}
		if left -= 32; left < 0 {
			panic(errMemory)
		}
		for {
			if left -= 16; left < 0 {
				panic(errMemory)
			}
			end := i
			if strings.HasPrefix(s[i:], `"`) {
				for end++; ; end += 2 {
					next := strings.IndexByte(s[end:], '"')
					if next < 0 {
						badLine(line, ": this quote is never closed")
					}
					end += next
					if !strings.HasPrefix(s[end+1:], `"`) {
						break
					}
				}
				cell := s[i+1 : end]
				row.cells = append(row.cells, strings.ReplaceAll(cell, `""`, `"`))
				line += strings.Count(cell, "\n")
				i = end + 1
			} else {
				for end < len(s) && s[end] != by && s[end] != '\n' && s[end] != '"' {
					end++
				}
				if end < len(s) && s[end] == '"' {
					badLine(line, ": a cell with quotes in it must be in quotes itself")
				}
				if end < len(s) && s[end] == '\n' && end > i && s[end-1] == '\r' {
					end--
				}
				row.cells = append(row.cells, s[i:end])
				i = end
			}
			if i >= len(s) || newline() {
				break
			}
			if s[i] != by {
				badLine(line, ": expected the end of the cell after the quote")
			}
			i++
		}
		rows = append(rows, row)
	}
	return rows
}

func (p *Program) toCSV(w *writer, v any, t, by string) {
	row := elem(t)
	add := func(i, count int, s string) {
		if i > 0 {
			w.add(by)
		}
		quoted := count == 1
		if s != "" {
			quoted = strings.ContainsAny(s, "\"\n\r\ufeff"+by) || strings.Trim(s, " \t") != s
		}
		if quoted {
			s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		}
		w.add(s)
	}
	cell := func(v any, t string) string {
		switch v := v.(type) {
		case float64:
			return formatOfType(v, t)
		case bool:
			return strconv.FormatBool(v)
		}
		return v.(string)
	}
	fields := p.types.Archetypes[row]
	if !isArray(row) {
		for i, f := range fields {
			add(i, len(fields), f[0])
		}
		w.add("\n")
	}
	rows, _ := listOf(v)
	for i := range rows.n {
		if w.err != nil {
			return
		}
		r := rows.at(i)
		if cells, ok := listOf(r); ok {
			for i := range cells.n {
				add(i, cells.n, cell(cells.at(i), elem(row)))
			}
		} else {
			for i, f := range fields {
				add(i, len(fields), cell(r.(map[string]any)[f[0]], f[1]))
			}
		}
		w.add("\n")
	}
}
