package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestSavedFilterCRUD(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	f, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: " Bugs ", Query: " status:Todo label:bug "})
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "Bugs" || f.Query != "status:Todo label:bug" || f.ID == "" {
		t.Fatalf("created = %+v", f)
	}
	for _, in := range []model.CreateSavedFilterInput{
		{Name: "bugs", Query: "x"}, // duplicate, case-insensitive
	} {
		if _, err := s.CreateSavedFilter(ctx, in); !errors.Is(err, ErrConflict) {
			t.Errorf("duplicate %+v err = %v", in, err)
		}
	}
	for _, in := range []model.CreateSavedFilterInput{{Name: "", Query: "x"}, {Name: "n", Query: " "}} {
		if _, err := s.CreateSavedFilter(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid %+v err = %v", in, err)
		}
	}
	other, err := s.CreateSavedFilter(ctx, model.CreateSavedFilterInput{Name: "Alpha", Query: "priority:P0"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListSavedFilters(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "Alpha" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	name := "Renamed"
	got, err := s.UpdateSavedFilter(ctx, f.ID, model.UpdateSavedFilterInput{Name: &name})
	if err != nil || got.Name != "Renamed" || got.Query != f.Query {
		t.Fatalf("rename = %+v, %v", got, err)
	}
	clash := "alpha"
	if _, err := s.UpdateSavedFilter(ctx, f.ID, model.UpdateSavedFilterInput{Name: &clash}); !errors.Is(err, ErrConflict) {
		t.Errorf("rename clash err = %v", err)
	}
	if _, err := s.UpdateSavedFilter(ctx, "nope", model.UpdateSavedFilterInput{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing err = %v", err)
	}
	if err := s.DeleteSavedFilter(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSavedFilter(ctx, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice err = %v", err)
	}
}
