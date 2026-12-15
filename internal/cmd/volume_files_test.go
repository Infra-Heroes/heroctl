package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// volumeAPI serves a project with the app "web", which mounts one volume at mount.
func volumeAPI(t *testing.T, mounts ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "p1", "name": "shop"}})
		case "/api/v1/projects/p1/deployments/web":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "app_name": "web"})
		case "/api/v1/projects/p1/volumes":
			vols := []map[string]any{{"id": "other", "attached_deployment_id": "d2", "mount_path": "/elsewhere"}}
			for i, m := range mounts {
				vols = append(vols, map[string]any{"id": "v" + string(rune('1'+i)), "attached_deployment_id": "d1", "mount_path": m})
			}
			_ = json.NewEncoder(w).Encode(vols)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// runScriptsLocally runs the volume scripts with the local sh, as the app would.
func runScriptsLocally(t *testing.T) *[][]string {
	t.Helper()
	var calls [][]string
	old := runVolumeScript
	runVolumeScript = func(ctx context.Context, _ *Deps, _, _ string, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		calls = append(calls, argv)
		c := osexec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- test
		c.Stdin, c.Stdout = stdin, stdout
		err := c.Run()
		if ee, ok := err.(*osexec.ExitError); ok {
			return ee.ExitCode(), nil
		}
		return 0, err
	}
	t.Cleanup(func() { runVolumeScript = old })
	return &calls
}

func runVolumes(t *testing.T, srv *httptest.Server, stdin string, args ...string) (string, error) {
	t.Helper()
	c := volumesCmd(newTestDeps(srv))
	var out bytes.Buffer
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetIn(strings.NewReader(stdin))
	c.SetArgs(args)
	err := c.ExecuteContext(context.Background())
	return out.String(), err
}

func TestVolumesCpUploadDownloadAndRm(t *testing.T) {
	mount := t.TempDir()
	srv := volumeAPI(t, mount)
	runScriptsLocally(t)
	local := filepath.Join(t.TempDir(), "backup.sql")
	if err := os.WriteFile(local, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Into the volume's top folder, under the local name.
	if out, err := runVolumes(t, srv, "", "cp", local, "web:"+mount, "--project", "shop"); err != nil {
		t.Fatalf("upload: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(mount, "backup.sql")); string(b) != "SELECT 1;" {
		t.Fatalf("uploaded %q", b)
	}
	// From stdin, relative to the only volume, under a new name.
	if err := os.Mkdir(filepath.Join(mount, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if out, err := runVolumes(t, srv, "piped", "cp", "-", "web:sub/p.txt", "--project", "shop"); err != nil {
		t.Fatalf("upload stdin: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(mount, "sub", "p.txt")); string(b) != "piped" {
		t.Fatalf("piped %q", b)
	}

	// Down to stdout and into a local folder.
	out, err := runVolumes(t, srv, "", "cp", "web:"+mount+"/sub/p.txt", "-", "--project", "shop")
	if err != nil || out != "piped" {
		t.Fatalf("download stdout: %q %v", out, err)
	}
	dir := t.TempDir()
	if out, err := runVolumes(t, srv, "", "cp", "web:backup.sql", dir, "--project", "shop"); err != nil {
		t.Fatalf("download: %v %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "backup.sql")); string(b) != "SELECT 1;" {
		t.Fatalf("downloaded %q", b)
	}
	// A missing file leaves nothing behind.
	if _, err := runVolumes(t, srv, "", "cp", "web:nope", filepath.Join(dir, "x"), "--project", "shop"); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.heroctl-part")); !os.IsNotExist(err) {
		t.Error("a failed download left its part file")
	}

	// A folder needs -r; the volume itself cannot go.
	if _, err := runVolumes(t, srv, "", "rm", "web:sub", "--project", "shop", "--yes"); err == nil || !strings.Contains(err.Error(), "-r") {
		t.Fatalf("rm folder without -r: %v", err)
	}
	if out, err := runVolumes(t, srv, "", "rm", "web:sub", "-r", "--project", "shop", "--yes"); err != nil || !strings.Contains(out, "Deleted") {
		t.Fatalf("rm -r: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(mount, "sub")); !os.IsNotExist(err) {
		t.Error("folder still there")
	}
	if _, err := runVolumes(t, srv, "", "rm", "web:"+mount, "--project", "shop", "--yes"); err == nil || !strings.Contains(err.Error(), "volume itself") {
		t.Fatalf("rm mount: %v", err)
	}
}

func TestVolumesASymlinkCannotLeadOut(t *testing.T) {
	mount := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(mount, "escape")); err != nil {
		t.Fatal(err)
	}
	srv := volumeAPI(t, mount)
	runScriptsLocally(t)
	for _, args := range [][]string{
		{"cp", "web:escape/secret", "-"},
		{"rm", "web:escape/secret", "--yes"},
		{"cp", "-", "web:escape/new"},
	} {
		if _, err := runVolumes(t, srv, "x", append(args, "--project", "shop")...); err == nil || !strings.Contains(err.Error(), "inside the volume") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "secret")); string(b) != "no" {
		t.Error("the file outside changed")
	}
	// The link itself can be deleted; what it points to stays.
	if _, err := runVolumes(t, srv, "", "rm", "web:escape", "--project", "shop", "--yes"); err != nil {
		t.Fatalf("rm link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(mount, "escape")); !os.IsNotExist(err) {
		t.Error("the link is still there")
	}
	if _, err := os.Stat(filepath.Join(outside, "secret")); err != nil {
		t.Error("deleting the link removed its target")
	}
}

func TestVolumesLs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("stat -c needs GNU or busybox")
	}
	mount := t.TempDir()
	_ = os.Mkdir(filepath.Join(mount, "img"), 0o750)
	_ = os.WriteFile(filepath.Join(mount, "a.txt"), []byte("abc"), 0o600)
	srv := volumeAPI(t, mount)
	runScriptsLocally(t)
	out, err := runVolumes(t, srv, "", "ls", "web", "--project", "shop")
	if err != nil || !strings.Contains(out, "a.txt") || !strings.Contains(out, "img") {
		t.Fatalf("ls: %v\n%s", err, out)
	}
}

func TestVolumesRefusals(t *testing.T) {
	srv := volumeAPI(t, "/data", "/srv/media")
	calls := runScriptsLocally(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"cp", "a", "b"}, "one side must be"},
		{[]string{"cp", "web:/x", "web:/y"}, "one side must be"},
		{[]string{"cp", "web:rel", "-"}, "several volumes"},
		{[]string{"cp", "web:/etc/passwd", "-"}, "not on a volume"},
		{[]string{"rm", "web"}, "name it as"},
		{[]string{"cp", "-", "web:/data/"}, "name the file"},
		{[]string{"ls", "api"}, "deployment api"},
	} {
		_, err := runVolumes(t, srv, "", append(tc.args, "--project", "shop")...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v, want %q", tc.args, err, tc.want)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("a refused command reached the app: %v", *calls)
	}
	noVolumes := volumeAPI(t)
	if _, err := runVolumes(t, noVolumes, "", "ls", "web", "--project", "shop"); err == nil || !strings.Contains(err.Error(), "no volume mounted") {
		t.Errorf("no volumes: %v", err)
	}
}

func TestPickMountPrefersTheDeepestMount(t *testing.T) {
	mount, rel, err := pickMount([]string{"/data", "/data/media"}, "/data/media/a/../b.png")
	if err != nil || mount != "/data/media" || rel != "b.png" {
		t.Fatalf("%q %q %v", mount, rel, err)
	}
	if _, _, err := pickMount([]string{"/data"}, "/database/x"); err == nil {
		t.Error("/database is not below /data")
	}
	if _, _, err := pickMount([]string{"/data"}, "a\nb"); err == nil {
		t.Error("accepted a newline")
	}
}

func TestPrintListing(t *testing.T) {
	var b bytes.Buffer
	_ = printListing(&b, "directory|4096|0|img\nregular file|3|0|a|b.txt\nsymbolic link|4|0|l\nfifo|0|0|p\nbroken\nregular file|x|0|bad\n")
	got := b.String()
	for _, want := range []string{"dir    -", "file   3", "a|b.txt", "link", "other"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "bad") || strings.Contains(got, "broken") {
		t.Errorf("printed an unreadable line:\n%s", got)
	}
}

func TestSplitRemote(t *testing.T) {
	for in, want := range map[string]bool{"web:/data": true, "web:": true, "./web:x": false, "C:": true, "a.b:x": false, ":x": false, "plain": false} {
		if _, _, ok := splitRemote(in); ok != want {
			t.Errorf("%q: %v", in, ok)
		}
	}
}

func TestVolumeExitCodesAreExplained(t *testing.T) {
	old := runVolumeScript
	defer func() { runVolumeScript = old }()
	runVolumeScript = func(context.Context, *Deps, string, string, []string, io.Reader, io.Writer) (int, error) {
		return 42, nil
	}
	err := runVolumeOp(context.Background(), nil, "shop", volumeTarget{app: "web", mount: "/data"}, "read", nil, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "exit status 42") {
		t.Fatal(err)
	}
}
