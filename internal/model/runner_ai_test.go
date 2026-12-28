package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPackRefineContextSurvivesJSON(t *testing.T) {
	rc := RefineContext{RefinementID: "r", Title: "t", TaskID: "task", ImageIDs: []string{"i1"},
		Attached: map[string]RefineImage{"i2": {MediaType: "image/png", Data: []byte("secret bytes")}, "i1": {}},
		Comments: []RefineComment{{ID: "c1", Body: "b", ImageIDs: []string{"i2"}}, {ID: "c2"}}}
	b, err := json.Marshal(RunnerAIPayload{Context: new(PackRefineContext(rc))})
	if err != nil {
		t.Fatal(err)
	}
	var p RunnerAIPayload
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if want := []string{"i1", "i2"}; !reflect.DeepEqual(p.Context.AttachedIDs, want) {
		t.Errorf("attached = %v, want %v", p.Context.AttachedIDs, want)
	}
	got := p.Context.Unpack()
	rc.Attached = nil
	if !reflect.DeepEqual(got, rc) {
		t.Errorf("got %+v, want %+v", got, rc)
	}
}

func TestAIJobsNeedTheProtocolThatHasThem(t *testing.T) {
	for name, k := range RunnerJobKinds {
		if (k.Class == RunnerClassAI) != (k.MinProtocol == 2) {
			t.Errorf("%s: class %s, protocol %d", name, k.Class, k.MinProtocol)
		}
		if k.MinProtocol > RunnerProtocol {
			t.Errorf("%s needs a protocol this build does not speak", name)
		}
	}
}
