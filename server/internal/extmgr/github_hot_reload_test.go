package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestGitHubModuleRestoresSavedPreferencesAndSource(t *testing.T) {
	needsGitHubModule(t)
	id := githubwire.ID
	for _, choice := range []githubAuth{
		{Source: githubwire.SourceDevice},
		{Source: githubwire.SourceMachine, Machine: "preferred-computer"},
	} {
		t.Run(choice.Source, func(t *testing.T) {
			ctx := t.Context()
			h := newTestManager(t)
			store := newKeepStore()
			h.store = store
			h.ctx = ctx
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("the disabled connector reached GitHub: %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			t.Cleanup(upstream.Close)
			h.cfg.GitHub = &githubwire.Config{APIRoot: upstream.URL, Auth: githubwire.AuthConfig{FromMachine: "default-computer"}}
			h.connectors = connector.NewRegistry(nil)
			h.connectors.Start(ctx, h.connectorChanged, h.logf)
			t.Cleanup(h.connectors.Stop)
			prefs := connectorSettings{
				Switch:  map[string]bool{id: false},
				Archive: map[string]bool{id: false},
				Options: map[string]json.RawMessage{id: json.RawMessage(`{"muted_repos":["example/project"]}`)},
			}
			if err := store.PutSetting(ctx, connectorSettingsKey, prefs); err != nil {
				t.Fatal(err)
			}
			if err := store.PutSetting(ctx, githubAuthKey, choice); err != nil {
				t.Fatal(err)
			}
			secret := []byte(`{"token":"fixture"}`)
			if err := h.secretsFor(id).Save(ctx, secret); err != nil {
				t.Fatal(err)
			}
			assertSaved := func() {
				t.Helper()
				var gotPrefs connectorSettings
				if found, err := store.Setting(ctx, connectorSettingsKey, &gotPrefs); err != nil || !found || !reflect.DeepEqual(gotPrefs, prefs) {
					t.Fatalf("saved connector preferences changed: %+v, %v", gotPrefs, err)
				}
				var gotChoice githubAuth
				if found, err := store.Setting(ctx, githubAuthKey, &gotChoice); err != nil || !found || gotChoice != choice {
					t.Fatalf("saved source changed: %+v, %v", gotChoice, err)
				}
				if got, err := h.secretsFor(id).Load(ctx); err != nil || string(got) != string(secret) {
					t.Fatalf("stored device login changed: %v", err)
				}
			}
			assertConnector := func() {
				t.Helper()
				c := h.githubConnector()
				if c == nil || h.connectors.Enabled(id) || h.connectors.Feeds(id, connector.FeedArchive) {
					t.Fatal("GitHub must be registered with its main and archive switches off")
				}
				if c.Source() != choice.Source || c.MachineID() != choice.Machine {
					t.Fatalf("connector source = %s / %s, want %+v", c.Source(), c.MachineID(), choice)
				}
				var opts githubwire.InboxOptions
				if err := json.Unmarshal(c.Options(), &opts); err != nil || !slices.Equal(opts.MutedRepos, []string{"example/project"}) {
					t.Fatalf("connector options = %+v, %v", opts, err)
				}
			}

			h.SyncModules(moduleswitch.Set{})
			assertConnector()
			h.SyncModules(moduleswitch.Off(id))
			if c := h.connectors.Get(id); c != nil {
				t.Fatalf("GitHub stayed registered while switched off: %T", c)
			}
			mux := http.NewServeMux()
			h.githubAuthRoutes(mux)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/connectors/github/auth", nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("auth while the module is off = %d", w.Code)
			}
			assertSaved()
			h.SyncModules(moduleswitch.Set{})
			assertConnector()
			assertSaved()
		})
	}
}

type drainingGitHubWatcher struct {
	githubwire.Connector
	started, stopping, release chan struct{}
}

func (*drainingGitHubWatcher) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{
		connector.CapStatus, connector.CapOptions, connector.CapEvents,
	}}
}

func (c *drainingGitHubWatcher) Watch(ctx context.Context, _ func(connector.Scope)) error {
	close(c.started)
	<-ctx.Done()
	close(c.stopping)
	<-c.release
	return nil
}

func TestGitHubModuleJoinsWatcherBeforeRapidReenable(t *testing.T) {
	needsGitHubModule(t)
	synctest.Test(t, func(t *testing.T) {
		h := newTestManager(t)
		h.ctx = t.Context()
		h.connectors = connector.NewRegistry(nil)
		old := &drainingGitHubWatcher{
			Connector: newTestGitHub(t, githubwire.Config{}, "", nil),
			started:   make(chan struct{}),
			stopping:  make(chan struct{}),
			release:   make(chan struct{}),
		}
		if err := h.addConnector(old); err != nil {
			t.Fatal(err)
		}
		h.connectors.Start(h.ctx, h.connectorChanged, h.logf)
		defer h.connectors.Stop()
		release := sync.OnceFunc(func() { close(old.release) })
		defer release()
		<-old.started

		off := moduleswitch.Off(githubwire.ID)
		disabled, reenabled := make(chan struct{}), make(chan struct{})
		go func() { h.SyncModules(off); close(disabled) }()
		<-old.stopping
		synctest.Wait()
		if c := h.connectors.Get(githubwire.ID); c != nil {
			t.Fatalf("registered %T while the previous watcher was still exiting", c)
		}
		select {
		case <-disabled:
			t.Fatal("disable returned before the watcher exited")
		default:
		}
		if h.moduleUpdates.TryLock() {
			h.moduleUpdates.Unlock()
			t.Fatal("module updates were released while the watcher was exiting")
		}
		requested := make(chan struct{})
		go func() {
			close(requested)
			h.SyncModules(moduleswitch.Set{})
			close(reenabled)
		}()
		<-requested
		release()
		<-disabled
		<-reenabled
		if h.githubConnector() == nil || !h.connectors.Enabled(githubwire.ID) {
			t.Fatal("GitHub did not restart after the previous watcher exited")
		}
		h.SyncModules(off)
		if h.connectors.Get(githubwire.ID) != nil || h.modules().On(githubwire.ID) {
			t.Fatal("the final off switch left GitHub active")
		}
	})
}

func TestGitHubModuleLeavesInstalledConnectorInPlace(t *testing.T) {
	needsGitHubModule(t)
	for _, fixture := range []struct {
		name    string
		startOn bool
	}{
		{name: "withdrawn builtin", startOn: true},
		{name: "standalone", startOn: false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			h := newTestManager(t)
			h.ctx = t.Context()
			h.connectors = connector.NewRegistry(nil)
			id := githubwire.ID
			off, on := moduleswitch.Off(id), moduleswitch.Set{}
			if fixture.startOn {
				h.SyncModules(on)
			} else {
				h.SyncModules(off)
			}
			thirdParty := proc.New(proc.Config{ID: id, Name: "GitHub extension", Manifest: connector.Manifest{
				Capabilities: []connector.Capability{connector.CapStatus}, Hosts: []string{"github.com"},
			}})
			if err := h.addExtensionConnector(h.ctx, thirdParty, false); err != nil {
				t.Fatal(err)
			}
			for _, choice := range []moduleswitch.Set{off, on, off} {
				h.SyncModules(choice)
				if c := h.connectors.Get(id); c != thirdParty || !h.connectors.Enabled(id) {
					t.Fatalf("toggle changed the installed connector: %T, enabled %t", c, h.connectors.Enabled(id))
				}
			}
			if fixture.startOn {
				h.removeExtensionConnector(id)
				if c := h.connectors.Get(id); c != nil {
					t.Fatalf("the handback restored %T while the module was off", c)
				}
				h.SyncModules(on)
			} else {
				h.SyncModules(on)
				h.removeExtensionConnector(id)
			}
			if h.githubConnector() == nil {
				t.Fatal("the enabled builtin did not return when the slot was free")
			}
		})
	}
}
