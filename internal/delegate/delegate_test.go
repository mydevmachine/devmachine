package delegate

import (
	"strings"
	"testing"

	"github.com/mydevmachine/devmachine/internal/auth"
)

const (
	keyA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	keyB = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB"
)

func TestSetRefusesWhatWouldReachMoreOrLess(t *testing.T) {
	devices := auth.File{Format: 1, Devices: []auth.Device{{Name: "laptop", Role: auth.Principal, Key: keyB}}}
	for want, d := range map[string]Delegate{
		"already trusted":  {Name: "alice", Key: keyB, To: []string{"bob"}, Can: Run},
		"name the":         {Name: "alice", Key: keyA, Can: Run},
		"reaches itself":   {Name: "alice", Key: keyA, To: []string{"alice"}, Can: Run},
		"not a level":      {Name: "alice", Key: keyA, To: []string{"bob"}, Can: "all"},
		"not a public key": {Name: "alice", Key: "x", To: []string{"bob"}, Can: Run},
	} {
		var f File
		if err := f.Set(d, devices); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestTheListRoundTripsAndForgetsAWorkspaceEverywhere(t *testing.T) {
	var f File
	for _, d := range []Delegate{
		{Name: "alice", Key: keyA, To: []string{"carol", "bob", "bob"}, Can: Run},
		{Name: "bob", Key: keyB, To: []string{"dave"}, Can: Read},
	} {
		if err := f.Set(d, auth.File{}); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"private.yml": "x"}
	if err := f.Put(files); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(files)
	if err != nil || len(got.Delegates) != 2 || strings.Join(got.Delegates[0].To, ",") != "bob,carol" {
		t.Fatalf("%v %+v", err, got)
	}
	alice, _ := got.Named("alice")
	if chains := got.Chains(alice); len(chains) != 1 || !strings.Contains(chains[0], "dave") {
		t.Fatalf("chains: %v", chains)
	}
	if !got.Forget("bob") || len(got.Delegates) != 1 || strings.Join(got.Delegates[0].To, ",") != "carol" {
		t.Fatalf("after forgetting bob: %+v", got)
	}
	if !got.Forget("carol") || len(got.Delegates) != 0 {
		t.Fatalf("a delegate with nowhere to work stayed: %+v", got)
	}
	if err := got.Put(files); err != nil || files[FileName] != "" || files["private.yml"] != "x" {
		t.Fatal(files, err)
	}
	if _, err := Parse(map[string]string{FileName: "format: 9\n"}); err == nil {
		t.Fatal("a newer list was read")
	}
}

func TestListsMadeApartKeepOnlyWhatBothAllow(t *testing.T) {
	a := File{Delegates: []Delegate{
		{Name: "alice", Key: keyA, To: []string{"bob", "carol"}, Can: Run},
		{Name: "dave", Key: keyB, To: []string{"bob"}, Can: Read},
	}}
	b := File{Delegates: []Delegate{{Name: "alice", Key: keyA, To: []string{"carol", "erin"}, Can: Sessions}}}
	for _, got := range []File{Meet(a, b), Meet(b, a)} {
		if len(got.Delegates) != 1 || strings.Join(got.Delegates[0].To, ",") != "carol" || got.Delegates[0].Can != Sessions {
			t.Fatalf("%+v", got)
		}
	}
	b.Delegates[0].Key = keyB
	if got := Meet(a, b); len(got.Delegates) != 0 {
		t.Fatalf("a delegate with another key: %+v", got)
	}
	b.Delegates[0].Key, b.Delegates[0].Can = keyA, "later"
	if got := Meet(a, b); len(got.Delegates) != 0 {
		t.Fatalf("a level nobody here knows: %+v", got)
	}
}
