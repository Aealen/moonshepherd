package store

import (
	"context"
	"encoding/json"
	"testing"
)

func createCmd(t *testing.T, st *Store, nodeID, parentID, cmdType, cmd, status string, createdAt int64) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"cmd": cmd})
	c := &Command{ID: "c_" + nodeID + "_" + cmdType + "_" + cmd + "_" + parentID + "_" + string(rune('a'+int(createdAt%26))),
		NodeID: nodeID, ParentID: parentID, Type: cmdType, Payload: payload, Status: status,
		CreatedBy: "tester", CreatedAt: createdAt}
	if err := st.CreateCommand(context.Background(), c); err != nil {
		t.Fatalf("CreateCommand: %v", err)
	}
	// CreateCommand 固定落 pending(状态由状态机迁移);测试直改状态模拟终态
	if status != "pending" {
		if _, err := st.DB.ExecContext(context.Background(),
			`UPDATE commands SET status = ? WHERE id = ?`, status, c.ID); err != nil {
			t.Fatalf("set status: %v", err)
		}
	}
}

func TestListCommandBatches(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	// 批次 b1:3 节点,2 成功 1 失败
	createCmd(t, st, "n1", "b1", "exec", "df -h", "success", 1000)
	createCmd(t, st, "n2", "b1", "exec", "df -h", "success", 1001)
	createCmd(t, st, "n3", "b1", "exec", "df -h", "failed", 1002)
	// 批次 b2(更新):2 节点 running
	createCmd(t, st, "n1", "b2", "exec", "free -m", "running", 2000)
	createCmd(t, st, "n2", "b2", "exec", "free -m", "sent", 2001)
	// 单条(无批次)不进批次列表
	createCmd(t, st, "n1", "", "exec", "uptime", "success", 3000)

	batches, total, err := st.ListCommandBatches(ctx, 1, 20)
	if err != nil {
		t.Fatalf("ListCommandBatches: %v", err)
	}
	if total != 2 || len(batches) != 2 {
		t.Fatalf("batches total=%d len=%d, want 2", total, len(batches))
	}
	// CreateCommand 强制 created_at=now():批次时间全等,顺序不定,按集合断言
	byID := map[string]CommandBatchSummary{}
	for _, b := range batches {
		byID[b.BatchID] = b
	}
	if len(byID) != 2 || byID["b1"].BatchID == "" || byID["b2"].BatchID == "" {
		t.Fatalf("batches: %v", batches)
	}
	b1 := byID["b1"]
	if b1.Total != 3 || b1.Success != 2 || b1.Failed != 1 || b1.Running != 0 {
		t.Fatalf("b1 stats: %+v", b1)
	}
	if b1.Cmd != "df -h" || b1.Type != "exec" {
		t.Fatalf("b1 summary: %+v", b1)
	}
	b2 := byID["b2"]
	if b2.Running != 2 || b2.Success != 0 {
		t.Fatalf("b2 stats: %+v", b2)
	}
}

func TestDistinctExecCommands(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	createCmd(t, st, "n1", "", "exec", "df -h", "success", 1000)
	createCmd(t, st, "n2", "", "exec", "df -h", "success", 1100) // 同文本去重,取最新
	createCmd(t, st, "n1", "", "exec", "free -m", "failed", 1200)
	createCmd(t, st, "n1", "", "probe", "", "success", 1300) // 非 exec 不入

	cmds, err := st.DistinctExecCommands(ctx, 10)
	if err != nil {
		t.Fatalf("DistinctExecCommands: %v", err)
	}
	if len(cmds) != 2 {
		t.Fatalf("cmds = %v, want [free -m, df -h]", cmds)
	}
	if cmds[0] != "free -m" || cmds[1] != "df -h" {
		t.Fatalf("order: %v", cmds)
	}
}

func TestListCommandsKeywordAndTime(t *testing.T) {
	st := openAlertTestStore(t)
	ctx := context.Background()

	// CreateCommand 强制 created_at=now()(服务端时间),时间过滤用相对 now 断言
	cur := now()
	createCmd(t, st, "n1", "", "exec", "docker ps", "success", cur)
	createCmd(t, st, "n1", "", "exec", "df -h", "success", cur)
	createCmd(t, st, "n2", "", "exec", "docker logs x", "failed", cur)

	// 关键词
	_, total, err := st.ListCommands(ctx, CommandFilter{Keyword: "docker"}, 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("keyword docker: total=%d err=%v", total, err)
	}
	// 时间范围:未来起点 → 0 条;过去起点 → 全部
	_, total, err = st.ListCommands(ctx, CommandFilter{Since: cur + 60}, 1, 20)
	if err != nil || total != 0 {
		t.Fatalf("since future: total=%d err=%v", total, err)
	}
	_, total, err = st.ListCommands(ctx, CommandFilter{Since: cur - 60}, 1, 20)
	if err != nil || total != 3 {
		t.Fatalf("since past: total=%d err=%v", total, err)
	}
	// 组合:节点 + 关键词
	_, total, err = st.ListCommands(ctx, CommandFilter{NodeID: "n1", Keyword: "docker"}, 1, 20)
	if err != nil || total != 1 {
		t.Fatalf("node+keyword: total=%d err=%v", total, err)
	}
}
