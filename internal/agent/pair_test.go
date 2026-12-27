// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"encoding/json"
	"github.com/google/uuid"
	"testing"
)

func TestStageCompanion(t *testing.T) {
	q := testQueue(t, &fake{})
	s := q.store
	a := syntheticAction(t, s, "stage-create")
	p := Pair{Version: 1, Production: *a.Environment, Stage: uuid.NewString(), Baseline: uuid.NewString(), ProductionRevision: a.Revision, Claim: "new.test"}
	p.Signature = p.seal(s, a)
	if checkActions(s) == nil {
		t.Fatal("accepted missing companion")
	}
	set := func(f Pair) {
		data, _ := json.Marshal(f)
		_, e := s.db.Exec("UPDATE requests SET binding=json_set(binding,'$.Pair',json(?)) WHERE id=?", string(data), a.Job)
		must(t, e)
	}
	for _, change := range []func(*Pair){
		func(v *Pair) { v.Production, v.Stage = v.Stage, v.Production },
		func(v *Pair) { v.Baseline = uuid.NewString() },
		func(v *Pair) { v.StageRevision++ },
		func(v *Pair) { v.Signature = nil },
	} {
		bad := p
		change(&bad)
		set(bad)
		if checkActions(s) == nil {
			t.Fatal("accepted corruption")
		}
	}
	set(p)
	must(t, checkActions(s))
	cli := func(op, env string) string {
		r := request(op)
		data, _ := json.Marshal(r)
		must(t, s.insert(t.Context(), s.db, localActor, r, Binding{Environment: env}, data))
		return r.ID
	}
	other := uuid.NewString()
	backup := cli("backup", p.Stage)
	change := cli("deploy", other)
	j, e := s.next(blockers{Reserved: map[string]string{p.Stage: "stage.test"}})
	must(t, e)
	if j.ID != change {
		t.Fatal("missed reservation or ordering", j)
	}
	must(t, s.finish(a.Job, Result{Review, "inspect"}))
	w, e := q.waits(blockers{}, backup)
	must(t, e)
	if len(w) != 1 || w[0].WaitReason == "" || w[0].WaitReason == "ready for dispatch" {
		t.Fatal(w)
	}
	j, e = s.next(blockers{})
	must(t, e)
	if j.ID != change {
		t.Fatal("missed paired hold")
	}
}
