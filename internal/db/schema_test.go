package db

import (
	"context"
	"testing"
)

// Every table is STRICT (CLAUDE.md), and every migration sits in a
// milestone range from docs/contracts.md.
func TestSchemaRules(t *testing.T) {
	d := openTest(t)
	ctx := context.Background()
	if _, err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := d.R.QueryContext(ctx, `SELECT name, strict FROM pragma_table_list WHERE schema = 'main' AND type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var name string
		var strict int
		if err := rows.Scan(&name, &strict); err != nil {
			t.Fatal(err)
		}
		n++
		if strict != 1 {
			t.Errorf("table %s is not STRICT", name)
		}
	}
	if n < 8 {
		t.Errorf("only %d tables", n)
	}
	ms, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	ranges := [][2]int{{100, 199}, {200, 299}, {300, 399}, {400, 499}, {500, 599}, {600, 699}, {700, 799}, {800, 899}}
	for _, m := range ms {
		ok := false
		for _, r := range ranges {
			ok = ok || (m.Version >= r[0] && m.Version <= r[1])
		}
		if !ok {
			t.Errorf("%s is outside every milestone range", m.Name)
		}
	}
}
