package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func TestKeySetRepositoryActivationAndRotation(t *testing.T) {
	repo := NewKeySetRepository()
	now := time.Now().UTC()
	first, _ := domain.NewKeySet("robot-1", "v1", `{"keys":[{"kid":"k1","kty":"EC"}]}`, now)
	second, _ := domain.NewKeySet("robot-1", "v2", `{"keys":[{"kid":"k2","kty":"EC"}]}`, now.Add(time.Second))
	if err := repo.Put(first); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Current("robot-1"); !errors.Is(err, ErrKeySetNotFound) {
		t.Fatalf("unactivated key set error = %v", err)
	}
	if err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Put(second); err != nil {
		t.Fatal(err)
	}
	if err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v2"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Current("robot-1")
	if err != nil || got.Version != "v2" {
		t.Fatalf("current = %+v, %v", got, err)
	}
	if err := repo.RevokeAll(context.Background(), "robot-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Current("robot-1"); !errors.Is(err, ErrKeySetNotFound) {
		t.Fatalf("revoked key set error = %v", err)
	}
}
