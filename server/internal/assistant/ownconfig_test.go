package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// manager.json's supervision_batch_minutes is read with supervise_batch.go's bound, which managerjson_wire.go hands
// ownconfig: through readOwnConfig and readCommandGatePolicy, the bound reads and one past it does not.
func TestOwnConfigReadsWithTheSupervisionBatchBound(t *testing.T) {
	file := filepath.Join(t.TempDir(), "manager.json")
	for _, minutes := range []int{maxSupervisionBatchMinutes, maxSupervisionBatchMinutes + 1} {
		if err := os.WriteFile(file, []byte(fmt.Sprintf(`{"assistant":{"supervision_batch_minutes":%d}}`, minutes)), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := readOwnConfig(file)
		_, gateErr := readCommandGatePolicy(file)
		if want := minutes <= maxSupervisionBatchMinutes; (err == nil) != want || (gateErr == nil) != want {
			t.Fatalf("supervision_batch_minutes %d: %v, %v", minutes, err, gateErr)
		}
	}
}

// A manager.json that stops reading while the manager runs keeps the sections it last read: the next hello does not
// fall back to the bare defaults. And a manager does not start with one whose hello sections do not fit.
func TestOwnConfigKeepsTheLastThatRead(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "manager.json")
	if err := os.WriteFile(file, []byte(`{"assistant":{"owner":"Example"},"kb":{"enabled":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	if h := b.setHello(Hello{}); h.Owner != "Example" || h.KB == nil || !h.KB.Off {
		t.Fatalf("first hello %+v", h)
	}
	if err := os.WriteFile(file, []byte(`{"assistant":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if h := b.setHello(Hello{}); h.Owner != "Example" || h.KB == nil || !h.KB.Off {
		t.Fatalf("after a bad edit %+v", h)
	}
	if err := os.WriteFile(file, []byte(`{"assistant":{"owner":"Other"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if h := b.setHello(Hello{}); h.Owner != "Other" || h.KB.Off {
		t.Fatalf("fixed %+v", h)
	}
	if err := os.WriteFile(file, []byte(`{"agents":{"triage":"often"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := moveConfig(dir, file, nil, t.Logf); err == nil {
		t.Fatal("a manager started with agents of the wrong shape")
	}
}

// A built-in manager elsewhere (assistant.external) takes the hub's hello-era sections over from the handshake's
// answer into its manager.json, and goes by them; what it keeps of the hello has no copy of them left.
func TestSetHelloTakesTheHubsSectionsOver(t *testing.T) {
	file := filepath.Join(t.TempDir(), "manager.json")
	b := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	h := b.setHello(Hello{LegacyConfig: []byte(`{"assistant":{"owner":"Example"},"kb":{"enabled":false}}`)})
	if h.Owner != "Example" || h.KB == nil || !h.KB.Off || h.LegacyConfig != nil {
		t.Fatalf("hello %+v", h)
	}
	if c, err := readOwnConfig(file); err != nil || c.Assistant == nil || c.Assistant.Owner == nil || *c.Assistant.Owner != "Example" {
		t.Fatalf("manager.json %+v %v", c, err)
	}
}

// The hub's sections that could not be taken over (manager.json's directory a link to nothing) are still gone by, as
// the hello used to carry them: not the bare defaults (the knowledge base on).
func TestSetHelloUsesTheHubsSectionsItCouldNotTake(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "not-mounted"), filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	b := NewBusHub(BusOptions{ConfigFile: filepath.Join(dir, "gone", "manager.json"), Logf: t.Logf})
	h := b.setHello(Hello{LegacyConfig: []byte(`{"assistant":{"owner":"Example"},"kb":{"enabled":false}}`)})
	if h.Owner != "Example" || h.KB == nil || !h.KB.Off {
		t.Fatalf("hello %+v", h)
	}
	// manager.updated does not carry them again: they are still gone by until they are taken over.
	if h := b.setHello(Hello{}); h.Owner != "Example" || h.KB == nil || !h.KB.Off {
		t.Fatalf("after manager.updated %+v", h)
	}
	// Once the directory is there, the next hello takes them over, and they are manager.json's from then on.
	if err := os.Remove(filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "gone"), 0o700); err != nil {
		t.Fatal(err)
	}
	if h := b.setHello(Hello{}); h.Owner != "Example" || !h.KB.Off || b.legacy != nil {
		t.Fatalf("taken over %+v (pending %s)", h, b.legacy)
	}
	if c, err := readOwnConfig(filepath.Join(dir, "gone", "manager.json")); err != nil || c.KB == nil {
		t.Fatalf("manager.json %+v %v", c, err)
	}
}

func TestOwnConfigIgnoresLegacyWorkMachines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "manager.json")
	write := func(machine string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(`{"assistant":{"machine":"`+machine+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := Hello{Assistant: assistantwire.Placement{MachineID: "personal", Machines: []string{"personal", "work"}, WorkMachines: []string{"work"}}}
	write("personal")
	b := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	if got := b.setHello(h); got.Assistant.MachineID != "personal" || len(got.Assistant.WorkMachines) != 0 {
		t.Fatalf("personal placement: %+v", got.Assistant)
	}
	write("work")
	c, err := readOwnConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Over(h); got.Assistant.MachineID != "work" || len(got.Assistant.WorkMachines) != 0 {
		t.Fatalf("legacy work override: %+v", got.Assistant)
	}
	if got := b.setHello(h); got.Assistant.MachineID != "work" {
		t.Fatalf("live edit placement: %+v", got.Assistant)
	}
	// Even when an older hub sends WorkMachines in hello, the manager ignores it and accepts placement.
	fresh := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	raw, _ := json.Marshal(h)
	if err := fresh.onHello(raw); err != nil {
		t.Fatalf("handshake rejected legacy work assistant.machine: %v", err)
	}
	if got, err := fresh.Hello(context.Background()); err != nil || got.Assistant.MachineID != "work" || len(got.Assistant.WorkMachines) != 0 {
		t.Fatalf("fresh hello placement: %+v, %v", got.Assistant, err)
	}
}

// kb.speaker_turns_import defaults to false, is read once when the manager starts, and does not change if
// manager.json is edited while running or when a new hello arrives.
func TestSpeakerTurnsImportReadAtStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "manager.json")
	bOff := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	svcOff := New(Options{Hub: bOff, Logf: t.Logf})
	if bOff.speakerTurnsImport || svcOff.speakerTurnsImport.Load() || (recordingHost{s: svcOff}).SpeakerTurnsImport() {
		t.Fatal("kb.speaker_turns_import defaulted to true")
	}
	// Editing manager.json after start and processing a hello must not flip the switch on.
	if err := os.WriteFile(file, []byte(`{"kb":{"speaker_turns_import":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bOff.setHello(Hello{})
	if bOff.speakerTurnsImport || svcOff.speakerTurnsImport.Load() || (recordingHost{s: svcOff}).SpeakerTurnsImport() {
		t.Fatal("editing manager.json after start turned kb.speaker_turns_import on")
	}

	// Starting a fresh manager with kb.speaker_turns_import: true enables it, and clearing manager.json while
	// running does not turn it off until restart.
	bOn := NewBusHub(BusOptions{ConfigFile: file, Logf: t.Logf})
	svcOn := New(Options{Hub: bOn, Logf: t.Logf})
	if !bOn.speakerTurnsImport || !svcOn.speakerTurnsImport.Load() || !(recordingHost{s: svcOn}).SpeakerTurnsImport() {
		t.Fatal("kb.speaker_turns_import: true was not read at start")
	}
	if err := os.WriteFile(file, []byte(`{"kb":{"speaker_turns_import":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bOn.setHello(Hello{})
	if !bOn.speakerTurnsImport || !svcOn.speakerTurnsImport.Load() || !(recordingHost{s: svcOn}).SpeakerTurnsImport() {
		t.Fatal("editing manager.json after start turned kb.speaker_turns_import off")
	}
}
