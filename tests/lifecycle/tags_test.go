package lifecycle_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/shadeform/terraform-provider-shadeform/tests/lifecycle/internal/mockapi"
)

func createTagFailureCleanup(s *scenario) {
	s.edit(func(r *mockapi.State) { r.Failure = "create_tags_missing" })
	s.config(managed(dateA)+"\n"+`tags = ["batch"]`, "")
	s.plan("create")
	out, err := output(s.dir, s.env, s.engine, "apply", "-input=false", "-no-color", "plan.out")
	if err == nil || !strings.Contains(out, "Instance tags differ after apply") ||
		!strings.Contains(out, "Shadeform instance allocated-1 still exists") {
		s.t.Fatalf("expected a failed apply identifying the surviving allocation: %v\n%s", err, out)
	}
	remote := s.remote()
	if remote.Creates != 1 || remote.Instance["id"] != "allocated-1" || remote.Deletes != 0 || remote.Updates != 0 {
		s.t.Fatalf("unexpected allocation after tag verification failure: %+v", remote)
	}
	s.assertID("allocated-1")
	s.assertRemote(dateA, nil)
	s.destroy()
	if s.remote().Deletes != 1 {
		s.t.Fatal("expected one deletion of the original allocation")
	}
}

func renameWithTagDrift(s *scenario) {
	const setting = `tags = ["batch"]`
	s.config(setting, "")
	s.apply("create")
	id := s.remote().Instance["id"].(string)

	s.configNamed("renamed", setting, "")
	s.plan("update")
	s.edit(func(r *mockapi.State) { r.Instance["tags"] = []string{"external"} })
	s.cli("apply", "-input=false", "-no-color", "plan.out")
	remote := s.remote()
	if !reflect.DeepEqual(remote.UpdateBody, map[string]interface{}{"name": "renamed"}) ||
		remote.Instance["name"] != "renamed" || s.values()["name"] != "renamed" ||
		!reflect.DeepEqual(remote.Instance["tags"], []interface{}{"external"}) {
		s.t.Fatal("saved rename failed to preserve the external tags and record the new name")
	}

	// A fresh plan sees the drift and restores the configured tags on the same VM.
	s.apply("update")
	remote = s.remote()
	if remote.Updates != 2 || !reflect.DeepEqual(remote.UpdateBody, map[string]interface{}{"tags": []interface{}{"batch"}}) {
		s.t.Fatalf("expected a tag-only correction after the rename, got %+v", remote)
	}
	s.assertID(id)
	s.noChanges()
}

func tagsWithDeadlineDrift(s *scenario) {
	s.config(managed(dateA)+"\n"+`tags = ["staging"]`, "")
	s.apply("create")
	id := s.assertState(true, dateA, dateA)

	s.config(managed(dateA)+"\n"+`tags = ["batch", "staging"]`, "")
	s.plan("update")
	s.setRemoteDate(dateB)
	s.cli("apply", "-input=false", "-no-color", "plan.out")

	wantTags := []interface{}{"batch", "staging"}
	remote := s.remote()
	if remote.Updates != 1 || !reflect.DeepEqual(remote.UpdateBody, map[string]interface{}{"tags": wantTags}) ||
		!reflect.DeepEqual(remote.Instance["tags"], wantTags) || !reflect.DeepEqual(s.values()["tags"], wantTags) {
		s.t.Fatal("saved tag-only update did not persist the requested tags")
	}
	s.assertID(id)
	s.assertRemote(dateB, nil)
	s.assertState(true, dateA, dateB)

	// A fresh plan now sees the external deadline and restores the configured date.
	s.apply("update")
	remote = s.remote()
	wantBody := map[string]interface{}{"auto_delete": map[string]interface{}{"date_threshold": dateA}}
	if remote.Updates != 2 || !reflect.DeepEqual(remote.UpdateBody, wantBody) {
		s.t.Fatalf("expected a deadline-only correction, got %v", remote.UpdateBody)
	}
	s.assertID(id)
	s.assertState(true, dateA, dateA)
	s.noChanges()
}

func tagLifecycle(s *scenario) {
	const settings = `tags = ["batch", "staging"]`
	wantTags := []interface{}{"batch", "staging"}
	s.config(settings, "")
	s.apply("create")
	remote := s.remote()
	if got := recordedCreateBody(s.t, remote)["tags"]; !reflect.DeepEqual(got, wantTags) || remote.Updates != 0 {
		s.t.Fatalf("initial create tags = %v, updates = %d", got, remote.Updates)
	}
	id := remote.Instance["id"].(string)
	s.noChanges()

	// Reordering tags alone is a no-op. Other externally changed tags are drift.
	s.edit(func(r *mockapi.State) {
		r.Instance["tags"] = []string{"staging", "batch"}
		r.Instance["auto_delete"] = map[string]interface{}{"date_threshold": dateA, "spend_threshold": "0.50"}
	})
	s.noChanges()
	s.edit(func(r *mockapi.State) { r.Instance["tags"] = []string{"external", "staging"} })
	s.apply("update")
	remote = s.remote()
	if remote.Updates != 1 || !reflect.DeepEqual(remote.UpdateBody, map[string]interface{}{"tags": wantTags}) {
		s.t.Fatalf("drift correction sent %d updates, last body = %v", remote.Updates, remote.UpdateBody)
	}
	s.assertRemote(dateA, "0.50")
	s.assertID(id)
	s.noChanges()

	// Removing the argument drops management. The next explicit empty set
	// adopts management again, even if the API reports no tags on refresh.
	s.config("", "")
	s.apply("update")
	remote = s.remote()
	if remote.Updates != 1 || !reflect.DeepEqual(remote.Instance["tags"], wantTags) || s.values()["tags"] != nil {
		s.t.Fatal("removing tags mutated or adopted remote tags")
	}
	s.edit(func(r *mockapi.State) { r.Instance["tags"] = []string{"external"} })
	s.noChanges()
	s.config("tags = []", "")
	s.apply("update")
	empty := []interface{}{}
	remote = s.remote()
	if remote.Updates != 2 || !reflect.DeepEqual(remote.UpdateBody, map[string]interface{}{"tags": empty}) || !reflect.DeepEqual(s.values()["tags"], empty) {
		s.t.Fatalf("explicit clear: update body = %v, state = %v", remote.UpdateBody, s.values()["tags"])
	}
	s.edit(func(r *mockapi.State) { delete(r.Instance, "tags") })
	s.noChanges()
	s.edit(func(r *mockapi.State) { r.Instance["tags"] = []string{"added-after-clear"} })
	s.apply("update")
	s.assertID(id)
	s.assertRemote(dateA, "0.50")
	s.noChanges()

	s.config(settings, "")
	s.cli("apply", "-replace="+address, "-auto-approve", "-input=false", "-no-color")
	remote = s.remote()
	if remote.Creates != 2 || remote.Deletes != 1 || remote.Updates != 3 || remote.Instance["id"] == id || !reflect.DeepEqual(recordedCreateBody(s.t, remote)["tags"], wantTags) {
		s.t.Fatal("replacement did not receive configured tags in the initial create request")
	}
	s.noChanges()
}

func templateTagLifecycle(s *scenario) {
	const template = "template_id = \"template-test\"\n"
	s.edit(func(r *mockapi.State) { r.TemplateTags = []string{"template-tag"} })
	for _, tc := range []struct {
		setting string
		want    interface{}
	}{
		{"", nil},
		{"tags = []", []interface{}{}},
		{`tags = ["override"]`, []interface{}{"override"}},
	} {
		s.config(template+tc.setting, "")
		s.apply("create")
		remote := s.remote()
		tags, sent := recordedCreateBody(s.t, remote)["tags"]
		if sent != (tc.want != nil) || !reflect.DeepEqual(tags, tc.want) || remote.Updates != 0 ||
			!reflect.DeepEqual(s.values()["tags"], tc.want) {
			s.t.Fatalf("template %q: create tags=%v, present=%t, updates=%d", tc.setting, tags, sent, remote.Updates)
		}
		wantRemote := tc.want
		if wantRemote == nil {
			wantRemote = []interface{}{"template-tag"}
		}
		if !reflect.DeepEqual(remote.Instance["tags"], wantRemote) {
			s.t.Fatalf("template %q: remote tags=%v, want %v", tc.setting, remote.Instance["tags"], wantRemote)
		}
		s.noChanges()
		s.destroy()
	}
}

// Exercise an upgrade with state actually written by the released v0.2.0 schema.
func TestTagStateUpgrade(t *testing.T) {
	engines := lifecycleEngines(t)
	source := t.TempDir()
	archive := filepath.Join(t.TempDir(), "v0.2.0.tar")
	command(t, "../..", nil, "git", "archive", "--output", archive, "v0.2.0", "go.mod", "go.sum", "internal", "tests/lifecycle/fixture", "tests/lifecycle/internal")
	command(t, source, nil, "tar", "-xf", archive)
	oldDir, currentDir := t.TempDir(), t.TempDir()
	command(t, source, nil, "go", "build", "-buildvcs=false", "-o", filepath.Join(oldDir, "terraform-provider-shadeform"), "./tests/lifecycle/fixture")
	command(t, ".", nil, "go", "build", "-buildvcs=false", "-o", filepath.Join(currentDir, "terraform-provider-shadeform"), "./fixture")

	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			t.Parallel()
			s := newScenario(t, engine.binary, oldDir, forkProviderAddress)
			s.config("", "")
			s.seed(dateA)
			s.edit(func(r *mockapi.State) { r.Instance["tags"] = []string{"existing"} })
			s.cli("import", "-input=false", "-no-color", address, "imported-1")
			if _, exists := s.rawInstanceState().Attributes["tags"]; exists {
				t.Fatal("expected v0.2.0 state without a tags attribute")
			}
			s.useProvider(currentDir)
			s.cli("plan", "-refresh=false", "-detailed-exitcode", "-input=false", "-no-color")
			s.noChanges()
			if s.values()["tags"] != nil || !reflect.DeepEqual(s.remote().Instance["tags"], []interface{}{"existing"}) {
				t.Fatal("upgrade adopted or removed remote tags")
			}
			s.config(`tags = ["adopted"]`, "")
			s.apply("update")
			s.assertID("imported-1")
			s.assertRemote(dateA, "0.50")
			s.noChanges()
		})
	}
}
