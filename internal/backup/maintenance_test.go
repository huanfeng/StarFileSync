package backup

import (
	"context"
	"testing"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/maintenance"
)

func TestMaintain_RunsAutoMaintenance(t *testing.T) {
	m := newManager(t)
	if err := Maintain(context.Background(), m, testRepo); err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	dr, ok := openRepo(t, m).(repo.DirectRepository)
	if !ok {
		t.Fatal("repository is not direct")
	}
	sched, err := maintenance.GetSchedule(context.Background(), dr)
	if err != nil {
		t.Fatalf("GetSchedule: %v", err)
	}
	if len(sched.Runs) == 0 {
		t.Error("no maintenance runs recorded (owner mismatch or not executed?)")
	}
}

func TestMaintain_UnknownRepoFails(t *testing.T) {
	m := newManager(t)
	if err := Maintain(context.Background(), m, "nope"); err == nil {
		t.Fatal("Maintain(unknown repo) = nil, want error")
	}
}
