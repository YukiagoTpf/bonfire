package herdr

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestLayoutMethods(t *testing.T) {
	f := newFake(t)
	ok := func(json.RawMessage) (any, error) { return map[string]any{"type": "ok"}, nil }
	for _, m := range []string{"pane.rename", "tab.rename", "tab.move", "tab.close", "layout.set_split_ratio"} {
		f.handle(m, ok)
	}
	f.handle("pane.split", func(json.RawMessage) (any, error) {
		return json.RawMessage(`{"type":"pane_info","pane":{"pane_id":"w1:p3","tab_id":"w1:t2","workspace_id":"w1"}}`), nil
	})
	f.handle("layout.export", func(json.RawMessage) (any, error) {
		return json.RawMessage(`{"type":"layout_export","layout":{"workspace_id":"w1","tab_id":"w1:t2","zoomed":false,"focused_pane_id":"w1:p2",
			"root":{"type":"split","direction":"right","ratio":0.5,"first":{"type":"pane","pane_id":"w1:p2"},"second":{"type":"pane","pane_id":"w1:p3","label":"tests"}}}}`), nil
	})
	c := New(f.path)
	ctx := context.Background()

	p, err := c.PaneSplit(ctx, PaneSplit{TargetPaneID: "w1:p2", Direction: SplitRight, Cwd: "/home/me/project"})
	if err != nil || p.PaneID != "w1:p3" || p.TabID != "w1:t2" {
		t.Fatalf("split: %+v %v", p, err)
	}
	if got := f.lastParams("pane.split"); got["target_pane_id"] != "w1:p2" || got["direction"] != "right" || got["focus"] != false {
		t.Fatalf("split params %v", got)
	}
	tree, err := c.LayoutExport(ctx, "w1:t2")
	if err != nil || tree.Root.Type != "split" || tree.Root.Second.PaneID != "w1:p3" || tree.Root.Second.Label != "tests" {
		t.Fatalf("export: %+v %v", tree, err)
	}
	if err := c.LayoutSetSplitRatio(ctx, "w1:t2", nil, 0.5); err != nil {
		t.Fatal(err)
	}
	if got := f.lastParams("layout.set_split_ratio"); !reflect.DeepEqual(got["path"], []any{}) || got["ratio"] != 0.5 {
		t.Fatalf("ratio params %v", got)
	}
	if err := c.TabMove(ctx, "w1:t3", 0); err != nil {
		t.Fatal(err)
	}
	if got := f.lastParams("tab.move"); got["insert_index"] != float64(0) || got["tab_id"] != "w1:t3" {
		t.Fatalf("move params %v", got)
	}
	if err := c.PaneRename(ctx, "w1:p3", "tests"); err != nil {
		t.Fatal(err)
	}
	if err := c.TabRename(ctx, "w1:t2", "Keeper"); err != nil {
		t.Fatal(err)
	}
	if err := c.TabClose(ctx, "w1:t2"); err != nil {
		t.Fatal(err)
	}
	if got := f.lastParams("tab.close"); got["tab_id"] != "w1:t2" {
		t.Fatalf("close params %v", got)
	}
}
