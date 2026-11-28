package db

// RedDragon per-task egress override (Phase 2F): persisted per task, validated.

import "testing"

func TestTaskEgressRoundTrip(t *testing.T) {
	d := redragonTestDB(t)
	opts := TaskCreateOptions{TimeoutSeconds: 0, PlanHeartbeatSeconds: MinPlanHeartbeatSeconds, Egress: "proxy"}
	tk, err := d.CreateTaskWithOptions("egress test task", "goal", opts)
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	if tk.Egress != "proxy" {
		t.Fatalf("egress at creation = %q, want proxy", tk.Egress)
	}
	if got, _ := d.GetTask(tk.ID); got.Egress != "proxy" {
		t.Fatalf("egress after reload = %q", got.Egress)
	}
	if err := d.SetTaskEgress(tk.ID, "direct"); err != nil {
		t.Fatalf("SetTaskEgress: %v", err)
	}
	if got, _ := d.GetTask(tk.ID); got.Egress != "direct" {
		t.Fatalf("egress after update = %q, want direct", got.Egress)
	}
	// empty string clears the override (follow global)
	if err := d.SetTaskEgress(tk.ID, ""); err != nil {
		t.Fatalf("SetTaskEgress(empty): %v", err)
	}
	if got, _ := d.GetTask(tk.ID); got.Egress != "" {
		t.Fatalf("egress after clear = %q, want empty", got.Egress)
	}
	// invalid values rejected
	if err := d.SetTaskEgress(tk.ID, "socks5://evil"); err == nil {
		t.Fatal("invalid egress value must be rejected")
	}
}
