package timeline

import (
	"context"
	"testing"

	"go.uber.org/zap"
)

// newTestProcessor returns a processor for a new, empty timeline, along
// with the timeline itself. Only the fields needed for processing entities
// are filled in.
func newTestProcessor(t *testing.T) (*processor, *Timeline) {
	t.Helper()

	tl, err := Create(t.Context(), t.TempDir())
	if err != nil {
		t.Fatalf("creating timeline: %v", err)
	}
	t.Cleanup(func() { _ = tl.Close() })

	// entities are linked to the job that added them
	var jobID uint64
	err = tl.db.WritePool.QueryRowContext(t.Context(),
		`INSERT INTO jobs (type, state) VALUES (?, ?) RETURNING id`,
		JobTypeImport, JobStarted).Scan(&jobID)
	if err != nil {
		t.Fatalf("adding job: %v", err)
	}

	return &processor{
		tl:  tl,
		log: zap.NewNop(),
		ij: &ImportJob{
			job:            &ActiveJob{id: jobID},
			newEntityCount: new(int64),
		},
	}, tl
}

// processTestEntity processes a single entity in its own transaction.
func processTestEntity(ctx context.Context, t *testing.T, p *processor, e Entity) latentID {
	t.Helper()

	tx, err := p.tl.db.WritePool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	id, err := p.processEntity(ctx, tx, e)
	if err != nil {
		t.Fatalf("processing entity %s: %v", e.Name, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func identifying(name, value string) Attribute {
	return Attribute{Name: name, Value: value, Identifying: true}
}

// If one incoming entity (a contact, say) has identifying attributes that
// currently belong to multiple entities, they are merged; and the rest of
// the incoming information needs to end up on the one that remains.
func TestProcessEntityThatMergesOthers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		existing   []Entity
		incoming   Entity
		expectName string
		expectRows int
	}{
		{
			name: "unnamed entities take the incoming name",
			existing: []Entity{
				{Attributes: []Attribute{identifying(AttributePhoneNumber, "+13035550123")}},
				{Attributes: []Attribute{identifying(AttributeEmail, "ruth@example.com")}},
			},
			incoming:   Entity{Name: "Ruth Ellis"},
			expectName: "Ruth Ellis",
			expectRows: 1,
		},
		{
			name: "existing name is kept",
			existing: []Entity{
				{Attributes: []Attribute{identifying(AttributePhoneNumber, "+13035550123")}},
				{Name: "Ruth Ellis", Attributes: []Attribute{identifying(AttributeEmail, "ruth@example.com")}},
			},
			incoming:   Entity{Name: "Grandma"},
			expectName: "Ruth Ellis",
			expectRows: 1,
		},
		{
			name: "differently-named entities are not merged",
			existing: []Entity{
				{Name: "Ruth Ellis", Attributes: []Attribute{identifying(AttributePhoneNumber, "+13035550123")}},
				{Name: "Walter Ellis", Attributes: []Attribute{identifying(AttributeEmail, "ruth@example.com")}},
			},
			incoming:   Entity{Name: "Ruth Ellis"},
			expectName: "Ruth Ellis",
			expectRows: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			p, tl := newTestProcessor(t)

			for _, e := range tc.existing {
				processTestEntity(ctx, t, p, e)
			}

			tc.incoming.Attributes = []Attribute{
				identifying(AttributePhoneNumber, "+13035550123"),
				identifying(AttributeEmail, "ruth@example.com"),
				{Name: "note", Value: "Met at church"},
				{Name: "nickname", Value: "Ruthie"},
			}
			id := processTestEntity(ctx, t, p, tc.incoming)

			var rows int
			if err := tl.db.ReadPool.QueryRowContext(ctx, `SELECT count() FROM entities`).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if rows != tc.expectRows {
				t.Errorf("expected %d entities, got %d", tc.expectRows, rows)
			}

			merged, err := tl.LoadEntity(id.entityID)
			if err != nil {
				t.Fatalf("loading entity: %v", err)
			}
			if merged.Name != tc.expectName {
				t.Errorf("expected name %q, got %q", tc.expectName, merged.Name)
			}
			for _, attr := range tc.incoming.Attributes {
				if got := merged.AttributeValue(attr.Name); got != attr.Value {
					t.Errorf("attribute %s: expected %v, got %v", attr.Name, attr.Value, got)
				}
			}
		})
	}
}
