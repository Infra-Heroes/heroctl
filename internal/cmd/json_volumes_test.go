package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --json on the volume commands.

var (
	volumeKeys = ks("volume_id", "name", "size_gb", "status", "attached_deployment_id", "mount_path", "created_at")
	volData    = map[string]any{"id": "vol-1", "name": "data", "size_gb": 2, "status": "available", "created_at": "2026-12-01T10:00:00Z"}
	volUploads = map[string]any{"id": "vol-2", "name": "uploads", "size_gb": 5, "status": "attached",
		"attached_deployment_id": "dep-1", "mount_path": "/data", "created_at": "2026-12-02T10:00:00Z"}
)

// listing is the output of the "list" script for the folder /data.
const listing = "directory|4096|1700000000|img\nregular file|12|1700000060|a.txt\nsymbolic link|4|1700000120|l\nfifo|0|0|p\nbroken line\n"

// stubScripts replaces the scripts that run in the app: the listing script answers
// listing, the read script "file content", and an upload is swallowed.
func stubScripts(t *testing.T) {
	t.Helper()
	old := runVolumeScript
	runVolumeScript = func(_ context.Context, _ *Deps, _, _ string, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		switch argv[2] {
		case volumeScripts["list"]:
			_, _ = io.WriteString(stdout, listing)
		case volumeScripts["read"]:
			_, _ = io.WriteString(stdout, "file content")
		case volumeScripts["write"]:
			_, _ = io.Copy(io.Discard, stdin)
		}
		return 0, nil
	}
	t.Cleanup(func() { runVolumeScript = old })
}

// appWithVolume is an app "web" with the volume "uploads" mounted at /data.
func appWithVolume(t *testing.T, a *appAPI) {
	t.Helper()
	stubScripts(t)
	a.on("GET "+projPath+"/deployments/web", map[string]any{"id": "dep-1", "app_name": "web"})
	a.on("GET "+projPath+"/volumes", []map[string]any{volData, volUploads})
}

func volumeCases() []jsonCase {
	const vols = projPath + "/volumes"
	return []jsonCase{
		{
			name: "volumes create", root: volumesCmd, args: []string{"create", "data", "--size", "2", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("POST "+vols, volData) },
			keys:  append(append([]string{}, volumeKeys...), "project"),
			fields: map[string]any{"volume_id": "vol-1", "name": "data", "size_gb": 2.0, "status": "available", "attached_deployment_id": nil,
				"mount_path": nil, "created_at": "2026-12-01T10:00:00Z", "project": "app"},
			changes: []string{"POST " + vols},
		},
		{
			name: "volumes list", root: volumesCmd, args: []string{"list", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+vols, []map[string]any{volData, volUploads}) },
			array: true, items: 2, keys: volumeKeys,
			fields: map[string]any{"volume_id": "vol-1", "name": "data", "size_gb": 2.0, "status": "available", "attached_deployment_id": nil,
				"mount_path": nil, "created_at": "2026-12-01T10:00:00Z"},
		},
		{
			name: "volumes destroy", root: volumesCmd, args: []string{"destroy", "data", "--project", "app", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("DELETE "+vols+"/vol-1", nil)
			},
			keys:    ks("volume_id", "name", "project", "destroyed", "trash_until"),
			fields:  map[string]any{"volume_id": "vol-1", "name": "data", "project": "app", "destroyed": true},
			changes: []string{"DELETE " + vols + "/vol-1"},
		},
		{
			name: "volumes resize", root: volumesCmd, args: []string{"resize", "data", "--size", "4", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("POST "+vols+"/vol-1/resize", nil)
			},
			keys:    ks("volume_id", "name", "project", "old_size_gb", "size_gb", "changed"),
			fields:  map[string]any{"volume_id": "vol-1", "name": "data", "project": "app", "old_size_gb": 2.0, "size_gb": 4.0, "changed": true},
			changes: []string{"POST " + vols + "/vol-1/resize"},
		},
		{
			name: "volumes resize unchanged", root: volumesCmd, args: []string{"resize", "data", "--size", "2", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) { a.on("GET "+vols, []map[string]any{volData, volUploads}) },
			keys:  ks("volume_id", "name", "project", "old_size_gb", "size_gb", "changed"),
			fields: map[string]any{"volume_id": "vol-1", "name": "data", "project": "app", "old_size_gb": 2.0, "size_gb": 2.0,
				"changed": false},
			noFail: true,
		},
		{
			name: "volumes ls", root: volumesCmd, args: []string{"ls", "web", "--project", "app"},
			setup: appWithVolume,
			array: true, items: 4, keys: ks("type", "size_bytes", "modified_at", "name", "path"),
			fields: map[string]any{"type": "dir", "size_bytes": nil, "modified_at": "2023-11-14T22:13:20Z", "name": "img", "path": "/data/img"},
		},
		{
			name: "volumes cp upload", root: volumesCmd, args: []string{"cp", "{tmp}/backup.sql", "web:/data/", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				appWithVolume(t, a)
			},
			keys: ks("app_name", "project", "direction", "source", "destination"),
			fields: map[string]any{"app_name": "web", "project": "app", "direction": "upload", "source": "{tmp}/backup.sql",
				"destination": "web:/data/backup.sql"},
		},
		{
			name: "volumes cp download", root: volumesCmd, args: []string{"cp", "web:/data/report.pdf", "{tmp}/", "--project", "app"},
			setup: appWithVolume,
			keys:  ks("app_name", "project", "direction", "source", "destination"),
			fields: map[string]any{"app_name": "web", "project": "app", "direction": "download", "source": "web:/data/report.pdf",
				"destination": "{tmp}/report.pdf"},
		},
		{
			name: "volumes rm", root: volumesCmd, args: []string{"rm", "web:/data/cache", "-r", "--project", "app", "--yes"},
			setup:  appWithVolume,
			keys:   ks("app_name", "project", "path", "recursive", "deleted"),
			fields: map[string]any{"app_name": "web", "project": "app", "path": "/data/cache", "recursive": true, "deleted": true},
		},
		{
			name: "volumes snapshots list", root: volumesCmd, args: []string{"snapshots", "list", "data", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("GET "+vols+"/vol-1/snapshots", map[string]any{"snapshots": []map[string]any{
					{"name": "auto-2026-12-14T02:00:00Z", "size_bytes": 1073741824}, {"name": "manual-1"}}})
			},
			array: true, items: 2, keys: ks("name", "size_bytes", "kind"),
			fields: map[string]any{"name": "auto-2026-12-14T02:00:00Z", "size_bytes": 1073741824.0, "kind": "automatic"},
		},
		{
			name: "volumes snapshots create", root: volumesCmd, args: []string{"snapshots", "create", "data", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("POST "+vols+"/vol-1/snapshots", map[string]any{"name": "manual-2026-12-15T10:00:00Z"})
			},
			keys:    ks("volume", "volume_id", "project", "snapshot"),
			fields:  map[string]any{"volume": "data", "volume_id": "vol-1", "project": "app", "snapshot": "manual-2026-12-15T10:00:00Z"},
			changes: []string{"POST " + vols + "/vol-1/snapshots"},
		},
		{
			name: "volumes snapshots delete", root: volumesCmd, args: []string{"snapshots", "delete", "data", "snap-1", "--project", "app", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("DELETE "+vols+"/vol-1/snapshots/snap-1", nil)
			},
			keys:    ks("volume", "volume_id", "project", "snapshot", "deleted"),
			fields:  map[string]any{"volume": "data", "volume_id": "vol-1", "project": "app", "snapshot": "snap-1", "deleted": true},
			changes: []string{"DELETE " + vols + "/vol-1/snapshots/snap-1"},
		},
		{
			name: "volumes snapshots restore", root: volumesCmd, args: []string{"snapshots", "restore", "data", "snap-1", "--project", "app", "--yes"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("POST "+vols+"/vol-1/snapshots/snap-1/restore", nil)
			},
			keys:    ks("volume", "volume_id", "project", "snapshot", "restored"),
			fields:  map[string]any{"volume": "data", "volume_id": "vol-1", "project": "app", "snapshot": "snap-1", "restored": true},
			changes: []string{"POST " + vols + "/vol-1/snapshots/snap-1/restore"},
		},
		{
			name: "volumes snapshots schedule", root: volumesCmd, args: []string{"snapshots", "schedule", "data", "--project", "app"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("GET "+vols+"/vol-1/snapshot-policy", policyBody)
			},
			keys: policyKeys,
			fields: map[string]any{"volume": "data", "volume_id": "vol-1", "project": "app", "configured": true, "enabled": true, "hour_utc": 3.0,
				"keep": 10.0, "last_run_at": "2026-12-15T03:00:12Z", "last_status": "ok", "last_error": nil},
		},
		{
			name: "volumes snapshots schedule set", root: volumesCmd,
			args: []string{"snapshots", "schedule", "data", "--project", "app", "--at", "3", "--keep", "10"},
			setup: func(t *testing.T, a *appAPI) {
				a.on("GET "+vols, []map[string]any{volData, volUploads})
				a.on("PUT "+vols+"/vol-1/snapshot-policy", policyBody)
			},
			keys:    policyKeys,
			fields:  map[string]any{"volume": "data", "volume_id": "vol-1", "enabled": true, "hour_utc": 3.0, "keep": 10.0},
			changes: []string{"PUT " + vols + "/vol-1/snapshot-policy"},
		},
	}
}

var (
	policyKeys = ks("volume", "volume_id", "project", "configured", "enabled", "hour_utc", "keep", "last_run_at", "last_status", "last_error")
	policyBody = map[string]any{"configured": true, "enabled": true, "hour_utc": 3, "keep": 10, "last_run_at": "2026-12-15T03:00:12Z", "last_status": "ok"}
)

func TestVolumesLsJSON_DirectoriesHaveNoSizeAndEveryEntryItsFullPath(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes ls")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "ls", "web:/data", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	items := jsonArray(t, r.stdout)
	want := []map[string]any{
		{"type": "dir", "size_bytes": nil, "modified_at": "2023-11-14T22:13:20Z", "name": "img", "path": "/data/img"},
		{"type": "file", "size_bytes": 12.0, "modified_at": "2023-11-14T22:14:20Z", "name": "a.txt", "path": "/data/a.txt"},
		{"type": "link", "size_bytes": 4.0, "modified_at": "2023-11-14T22:15:20Z", "name": "l", "path": "/data/l"},
		{"type": "other", "size_bytes": 0.0, "modified_at": "1970-01-01T00:00:00Z", "name": "p", "path": "/data/p"},
	}
	for i, w := range want {
		hasKeys(t, items[i].(map[string]any), "type", "size_bytes", "modified_at", "name", "path")
		hasFields(t, items[i].(map[string]any), w)
	}
	// A folder below the mount path: the paths are the full ones.
	r = api.run(t, c.root, "", "ls", "web:/data/sub", "--project", "app", "--json")
	hasFields(t, jsonArray(t, r.stdout)[0].(map[string]any), map[string]any{"path": "/data/sub/img", "name": "img"})
}

func TestVolumesLsJSON_AnEmptyFolderIsAnEmptyArray(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes ls")
	api := c.prepare(t)
	old := runVolumeScript
	runVolumeScript = func(context.Context, *Deps, string, string, []string, io.Reader, io.Writer) (int, error) {
		return 0, nil
	}
	t.Cleanup(func() { runVolumeScript = old })
	r := api.run(t, c.root, "", "ls", "web", "--project", "app", "--json")
	if r.err != nil || strings.TrimSpace(r.stdout) != "[]" {
		t.Errorf("err = %v, stdout = %q", r.err, r.stdout)
	}
}

func TestVolumesCpJSON_UploadFromStdinWorksAndTheCopiedLineStaysOnStderr(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes cp upload")
	api := c.prepare(t)
	r := api.run(t, c.root, "backup", "cp", "-", "web:/data/backup.sql", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasFields(t, m, map[string]any{"direction": "upload", "source": "-", "destination": "web:/data/backup.sql", "app_name": "web", "project": "app"})
	mustContain(t, "stderr", r.stderr, "Copied to web:/data/backup.sql")
	mustNotContain(t, "stdout", r.stdout, "Copied to")
}

func TestVolumesCpJSON_DownloadToStdoutIsRefusedBeforeAnyRequest(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes cp download")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "cp", "web:/data/report.pdf", "-", "--project", "app", "--json")
	want := "heroctl volumes cp cannot write the file to stdout with --json; give a local path"
	if r.err == nil || r.err.Error() != want {
		t.Fatalf("err = %v, want %q", r.err, want)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q", r.stdout)
	}
	if got := api.all(); len(got) != 0 {
		t.Errorf("requests = %v, want none", got)
	}
	// Without --json the file still goes to stdout.
	r = api.run(t, c.root, "", "cp", "web:/data/report.pdf", "-", "--project", "app")
	if r.err != nil || r.stdout != "file content" {
		t.Errorf("text mode: err = %v, stdout = %q", r.err, r.stdout)
	}
}

func TestVolumesCpJSON_DownloadWritesTheFileAndNamesIt(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes cp download")
	api := c.prepare(t)
	dir := t.TempDir()
	r := api.run(t, c.root, "", "cp", "web:/data/report.pdf", filepath.Join(dir, "out.pdf"), "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"direction": "download", "destination": filepath.Join(dir, "out.pdf")})
	if b, err := os.ReadFile(filepath.Join(dir, "out.pdf")); err != nil || string(b) != "file content" {
		t.Errorf("file = %q, %v", b, err)
	}
	mustContain(t, "stderr", r.stderr, "Copied to "+filepath.Join(dir, "out.pdf"))
}

func TestVolumesRmJSON_AFileIsNotRecursive(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes rm")
	api := c.prepare(t)
	r := api.run(t, c.root, "", "rm", "web:/data/old.log", "--project", "app", "--yes", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"path": "/data/old.log", "recursive": false, "deleted": true})
}

func TestSnapshotsListJSON_SizeIsNullWhenUnknown(t *testing.T) {
	c := caseNamed(t, volumeCases(), "volumes snapshots list")
	api := c.prepare(t)
	r := api.run(t, c.root, "", append(append([]string{}, c.args...), "--json")...)
	items := jsonArray(t, r.stdout)
	hasFields(t, items[1].(map[string]any), map[string]any{"name": "manual-1", "size_bytes": nil, "kind": "manual"})
}

func TestSnapshotsScheduleJSON_NotConfiguredAndOff(t *testing.T) {
	api := newAppAPI(t)
	api.on("GET "+projPath+"/volumes", []map[string]any{volData})
	api.on("GET "+projPath+"/volumes/vol-1/snapshot-policy", map[string]any{"configured": false, "enabled": false, "hour_utc": 2, "keep": 7})
	r := api.run(t, volumesCmd, "", "snapshots", "schedule", "data", "--project", "app", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	m := jsonObject(t, r.stdout)
	hasKeys(t, m, policyKeys...)
	hasFields(t, m, map[string]any{"configured": false, "enabled": false, "hour_utc": 2.0, "keep": 7.0, "last_run_at": nil, "last_status": nil, "last_error": nil})

	api.on("GET "+projPath+"/volumes/vol-1/snapshot-policy", map[string]any{"configured": true, "enabled": true, "hour_utc": 2, "keep": 7,
		"last_run_at": "2026-12-15T02:00:00Z", "last_status": "error", "last_error": "volume is attached"})
	r = api.run(t, volumesCmd, "", "snapshots", "schedule", "data", "--project", "app", "--json")
	hasFields(t, jsonObject(t, r.stdout), map[string]any{"last_status": "error", "last_error": "volume is attached"})
}
