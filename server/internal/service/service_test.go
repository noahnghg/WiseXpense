package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/noahnghg/WiseXpense/server/internal/store"
)

func TestDemoDataNeverReplacesRealData(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Save(ctx, []store.Account{{ID: "real", Name: "Chequing"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, keyDataMode, "live"); err != nil {
		t.Fatal(err)
	}
	svc, err := New(ctx, st, nil, Config{SetupToken: "not a token"}) // a bad token is not fatal
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DoSync(ctx, 0); err == nil {
		t.Error("sample data was loaded over a live database")
	}
	if a, _ := st.Accounts(ctx); len(a) != 1 || a[0].ID != "real" {
		t.Errorf("accounts = %+v", a)
	}
}
