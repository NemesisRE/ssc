package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssc", "state.json")
	if v := Load(path, "/a"); !reflect.DeepEqual(v, View{}) {
		t.Errorf("without a file: %+v", v)
	}
	a := View{Filter: map[string][]string{"jump": {"gate"}}, Sort: "address", Descending: true}
	b := View{Sort: "user"}
	for config, v := range map[string]View{"/a": a, "/b": b} {
		if err := Save(path, config, v); err != nil {
			t.Fatal(err)
		}
	}
	if got := Load(path, "/a"); !reflect.DeepEqual(got, a) {
		t.Errorf("got %+v", got)
	}
	if got := Load(path, "/b"); !reflect.DeepEqual(got, b) {
		t.Errorf("got %+v", got)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Load(path, "/a"); !reflect.DeepEqual(got, View{}) {
		t.Errorf("broken file: %+v", got)
	}
	if err := Save(path, "/a", a); err != nil || !reflect.DeepEqual(Load(path, "/a"), a) {
		t.Errorf("a broken file must be replaced: %v", err)
	}
}
