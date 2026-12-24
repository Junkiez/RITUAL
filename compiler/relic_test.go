package compiler

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRelic(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"lib.rit": `@relic("use fresh()") reveal ritual old(): number { give older(); }
@relic ritual older(): number { give 1; }
reveal ritual fresh(): number { give older(); }`,
		"main.rit": `summon { old as ancient, fresh } from "./lib.rit";
enchantment twice { ancient(); give unleash(); }
@twice @relic("use fresh() */ now") reveal ritual page(): number falters words { give ancient(); }
@twice ritual a(x): number { give x; }
@twice ritual b(x): number { give x; }
tell(ancient(), fresh(), a(1), b(2), [1].map(x => ancient()));`,
	})
	out, err := BuildFile(filepath.Join(dir, "main.rit"), "main.wasm")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range out.Warnings {
		got = append(got, strings.TrimPrefix(w, dir+string(filepath.Separator)))
	}
	slices.Sort(got)
	want := []string{"lib.rit:3:38: 'older' is a relic", "main.rit:2:21: 'old' is a relic: use fresh()",
		"main.rit:6:51: 'old' is a relic: use fresh()", "main.rit:6:6: 'old' is a relic: use fresh()"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if note := "\n * @deprecated use fresh() * / now */\nexport declare function page("; !strings.Contains(string(out.Types), note) {
		t.Errorf("typings:\n%s", out.Types)
	}
	wasm, warnings, err := CompileFile(filepath.Join(dir, "main.rit"))
	if err != nil || len(warnings) != len(want) {
		t.Fatal(err, warnings)
	}
	if got := runInGo(wasm); got != "1 1 1 2 1" {
		t.Error(got)
	}
}
