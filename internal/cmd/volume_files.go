package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Infra-Heroes/heroctl/internal/exec"
)

// Files on a volume, through the same exec session as `heroctl exec`. Each command runs one
// small POSIX sh script in the running app that resolves the path with realpath and refuses
// anything outside the volume's mount path, so neither ".." nor a symlink leads out of it.
// The same scripts back the file browser in the platform.

// volumeScripts: $1 is the mount path, $2 the path below it.
const volumeResolve = `
root=$(realpath "$1" 2>/dev/null) && [ -d "$root" ] || exit 3
t=$(realpath "$1/$2" 2>/dev/null) || exit 4
case "$t/" in "$root"/*) ;; *) exit 5 ;; esac
[ -e "$t" ] || [ -L "$t" ] || exit 4
`

const volumeResolveParent = `
root=$(realpath "$1" 2>/dev/null) && [ -d "$root" ] || exit 3
d=$(realpath "$1/$2" 2>/dev/null) || exit 4
case "$d/" in "$root"/*) ;; *) exit 5 ;; esac
[ -d "$d" ] || exit 6
t="$d/$3"
`

var volumeScripts = map[string]string{
	"list": volumeResolve + `
[ -d "$t" ] || exit 6
cd -- "$t" || exit 6
for f in * .[!.]* ..?*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  stat -c '%F|%s|%Y|%n' -- "$f" 2>/dev/null
done
exit 0
`,
	"read": volumeResolve + `
[ -f "$t" ] || exit 6
exec cat -- "$t"
`,
	"write": volumeResolveParent + `
[ -d "$t" ] && exit 8
tmp="$d/.hero-upload.$$"
cat > "$tmp" || { rm -f -- "$tmp"; exit 10; }
mv -f -- "$tmp" "$t" || { rm -f -- "$tmp"; exit 10; }
`,
	// Only the folder is resolved, so a symlink is deleted itself, wherever it points.
	"delete": `[ -z "$3" ] && exit 9
` + volumeResolveParent + `
[ -e "$t" ] || [ -L "$t" ] || exit 4
[ -d "$t" ] && [ ! -L "$t" ] && [ "$4" != "-r" ] && exit 11
rm -rf -- "$t" || exit 10
`,
}

var volumeExitMessages = map[int]string{
	3:  "the volume is not mounted in the running app",
	4:  "no such file or folder",
	5:  "the path must stay inside the volume",
	6:  "not a folder, or not a file",
	8:  "a folder with that name exists already",
	9:  "the volume itself cannot be deleted",
	10: "the app could not finish the operation",
	11: "that is a folder: pass -r to delete it with everything in it",
}

// runVolumeScript runs one script in the app; replaced in tests.
var runVolumeScript = func(ctx context.Context, deps *Deps, project, app string, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
	conn, err := connectApp(ctx, deps, project, app, "")
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	var stderr strings.Builder
	return exec.Run(ctx, conn, argv, stdin, stdout, &stderr)
}

// volumeTarget is a path on a volume the app has mounted.
type volumeTarget struct {
	app, mount, rel string
}

// mountsOf lists the mount paths of the volumes attached to the app.
func mountsOf(ctx context.Context, deps *Deps, projectName, app string) ([]string, error) {
	project, err := resolveProject(ctx, deps, projectName)
	if err != nil {
		return nil, err
	}
	dep, err := deps.Client.GetDeployment(ctx, project.ID, app)
	if err != nil {
		return nil, fmt.Errorf("deployment %s: %w", app, err)
	}
	vols, err := deps.Client.ListVolumes(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	var mounts []string
	for _, v := range vols {
		if v.AttachedDeploymentID != nil && *v.AttachedDeploymentID == dep.ID && v.MountPath != nil && *v.MountPath != "" {
			mounts = append(mounts, path.Clean(*v.MountPath))
		}
	}
	if len(mounts) == 0 {
		return nil, fmt.Errorf("%s has no volume mounted", app)
	}
	sort.Strings(mounts)
	return mounts, nil
}

// pickMount places a path on one of the mounts: an absolute path below a mount path, or a
// relative path when the app has exactly one volume.
func pickMount(mounts []string, p string) (mount, rel string, err error) {
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", "", errors.New("the path contains characters that are not allowed")
	}
	if !strings.HasPrefix(p, "/") {
		if len(mounts) != 1 {
			return "", "", fmt.Errorf("the app has several volumes (%s): give an absolute path", strings.Join(mounts, ", "))
		}
		p = path.Join(mounts[0], p)
	}
	clean := path.Clean(p)
	best := ""
	for _, m := range mounts {
		if (clean == m || strings.HasPrefix(clean, strings.TrimSuffix(m, "/")+"/")) && len(m) > len(best) {
			best = m
		}
	}
	if best == "" {
		return "", "", fmt.Errorf("%s is not on a volume of this app (mounted: %s)", p, strings.Join(mounts, ", "))
	}
	rel = strings.TrimPrefix(strings.TrimPrefix(clean, best), "/")
	return best, rel, nil
}

// splitRemote reads "app:path"; ok is false for a local path.
func splitRemote(arg string) (app, p string, ok bool) {
	i := strings.Index(arg, ":")
	if i <= 0 || strings.ContainsAny(arg[:i], "/\\.") {
		return "", "", false
	}
	return arg[:i], arg[i+1:], true
}

func resolveTarget(ctx context.Context, deps *Deps, project, app, p string) (volumeTarget, error) {
	mounts, err := mountsOf(ctx, deps, project, app)
	if err != nil {
		return volumeTarget{}, err
	}
	mount, rel, err := pickMount(mounts, p)
	if err != nil {
		return volumeTarget{}, err
	}
	return volumeTarget{app: app, mount: mount, rel: rel}, nil
}

func runVolumeOp(ctx context.Context, deps *Deps, project string, t volumeTarget, op string, args []string, stdin io.Reader, stdout io.Writer) error {
	argv := append([]string{"sh", "-c", volumeScripts[op], "sh", t.mount, t.rel}, args...)
	code, err := runVolumeScript(ctx, deps, project, t.app, argv, stdin, stdout)
	if err != nil {
		return err
	}
	if code != 0 {
		if msg, ok := volumeExitMessages[code]; ok {
			return errors.New(msg)
		}
		return fmt.Errorf("the app answered with exit status %d", code)
	}
	return nil
}

func volumesLsCmd(deps *Deps) *cobra.Command {
	var project string
	c := &cobra.Command{
		Use:   "ls <app>[:<path>] --project <project>",
		Short: "List the files on a volume of a running app",
		Long: longWithJSON(`List a folder on a volume the app has mounted. The path is absolute (below a mount
path) or relative to the app's only volume; without one, the volume's top folder is listed.

`+execHelpNote,
			`an array (empty: []), one object per entry: type (file, dir, link or other), size_bytes (null for a
directory), modified_at (RFC 3339 UTC), name, path (the full path inside the app).`),
		Example: "  heroctl volumes ls web --project shop\n  heroctl volumes ls web:/data/uploads --project shop",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			app, p, ok := splitRemote(args[0])
			if !ok {
				app, p = args[0], ""
			}
			ctx := cmd.Context()
			if p == "" {
				mounts, err := mountsOf(ctx, deps, project, app)
				if err != nil {
					return err
				}
				p = mounts[0]
			}
			t, err := resolveTarget(ctx, deps, project, app, p)
			if err != nil {
				return err
			}
			var out strings.Builder
			if err := runVolumeOp(ctx, deps, project, t, "list", nil, strings.NewReader(""), &out); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, listingJSON(path.Join(t.mount, t.rel), parseListing(out.String())))
			}
			return printListing(cmd.OutOrStdout(), out.String())
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = c.MarkFlagRequired("project")
	return markJSON(c)
}

// printListing writes the listing as the table volumes ls prints. The TUI's Files
// view reads it by position, so it must not change.
func printListing(w io.Writer, out string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TYPE\tSIZE\tMODIFIED\tNAME")
	for _, e := range parseListing(out) {
		shown := strconv.FormatInt(e.Size, 10)
		if e.Kind == "dir" {
			shown = "-"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Kind, shown, e.Modified.Local().Format("2006-01-02 15:04"), e.Name)
	}
	return tw.Flush()
}

func volumesCpCmd(deps *Deps) *cobra.Command {
	var project string
	c := &cobra.Command{
		Use:   "cp <source> <destination> --project <project>",
		Short: "Copy a file to or from a volume of a running app",
		Long: longWithJSON(`Copy one file between this machine and a volume the app has mounted. One side is
<app>:<path>; "-" is stdin or stdout. Copying to a folder keeps the file name; an existing
file is replaced.

`+execHelpNote,
			`one object: app_name, project, direction (upload or download), source, destination. For an
upload the source is the local file as given ("-": stdin) and the destination <app>:<full path>; for a
download the source is <app>:<full path> and the destination the local file. "Copied to ..." stays on
stderr. A download to "-" (the file on stdout) is refused with --json, before anything is sent: give a
local path.`),
		Example: "  heroctl volumes cp backup.sql web:/data/ --project shop\n" +
			"  heroctl volumes cp web:/data/report.pdf . --project shop\n" +
			"  heroctl volumes cp web:/data/app.log - --project shop | tail",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			srcApp, srcPath, srcRemote := splitRemote(args[0])
			dstApp, dstPath, dstRemote := splitRemote(args[1])
			switch {
			case srcRemote == dstRemote:
				return errors.New("one side must be <app>:<path> and the other a local file or -")
			case dstRemote:
				return upload(cmd, deps, project, args[0], dstApp, dstPath)
			case jsonMode(cmd) && args[1] == "-":
				return errors.New("heroctl volumes cp cannot write the file to stdout with --json; give a local path")
			default:
				return download(cmd, deps, project, srcApp, srcPath, args[1])
			}
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project name (required)")
	_ = c.MarkFlagRequired("project")
	return markJSON(c)
}

func upload(cmd *cobra.Command, deps *Deps, project, local, app, remote string) error {
	in := cmd.InOrStdin()
	name := ""
	if local != "-" {
		f, err := os.Open(local) // #nosec G304 -- the user names the file to upload
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in, name = f, path.Base(strings.ReplaceAll(local, "\\", "/"))
	}
	ctx := cmd.Context()
	mounts, err := mountsOf(ctx, deps, project, app)
	if err != nil {
		return err
	}
	dir, file := splitUploadTarget(mounts, remote, name)
	if file == "" || file == "." || file == ".." {
		return errors.New("name the file on the volume, for example web:/data/backup.sql")
	}
	mount, rel, err := pickMount(mounts, dir)
	if err != nil {
		return err
	}
	t := volumeTarget{app: app, mount: mount, rel: rel}
	if err := runVolumeOp(ctx, deps, project, t, "write", []string{file}, in, io.Discard); err != nil {
		return err
	}
	full := path.Join(t.mount, t.rel, file)
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Copied to %s:%s\n", app, full)
	if jsonMode(cmd) {
		return writeJSON(cmd, volumeCopiedJSON{AppName: app, Project: project, Direction: "upload", Source: local, Destination: app + ":" + full})
	}
	return nil
}

// splitUploadTarget splits where an upload goes into its folder and file name. A trailing
// slash, an empty path or a mount path itself mean "into this folder, under the local name".
func splitUploadTarget(mounts []string, remote, localName string) (dir, file string) {
	if remote == "" || strings.HasSuffix(remote, "/") {
		return remote, localName
	}
	for _, m := range mounts {
		if path.Clean(remote) == m {
			return remote, localName
		}
	}
	dir, file = path.Dir(remote), path.Base(remote)
	if dir == "." {
		dir = ""
	}
	return dir, file
}

func download(cmd *cobra.Command, deps *Deps, project, app, remote, local string) error {
	ctx := cmd.Context()
	t, err := resolveTarget(ctx, deps, project, app, remote)
	if err != nil {
		return err
	}
	if local == "-" {
		return runVolumeOp(ctx, deps, project, t, "read", nil, strings.NewReader(""), cmd.OutOrStdout())
	}
	if st, err := os.Stat(local); err == nil && st.IsDir() {
		local = path.Join(local, path.Base(t.rel))
	}
	tmp := local + ".heroctl-part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- the user names the destination
	if err != nil {
		return err
	}
	opErr := runVolumeOp(ctx, deps, project, t, "read", nil, strings.NewReader(""), f)
	closeErr := f.Close()
	if opErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return errors.Join(opErr, closeErr)
	}
	if err := os.Rename(tmp, local); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Copied to %s\n", local)
	if jsonMode(cmd) {
		return writeJSON(cmd, volumeCopiedJSON{
			AppName: app, Project: project, Direction: "download", Source: app + ":" + path.Join(t.mount, t.rel), Destination: local,
		})
	}
	return nil
}

func volumesRmCmd(deps *Deps) *cobra.Command {
	var (
		project   string
		recursive bool
		yes       func() bool
	)
	c := &cobra.Command{
		Use:   "rm <app>:<path> --project <project> [-r]",
		Short: "Delete a file or folder on a volume of a running app",
		Long: longWithJSON(`Delete a file on a volume the app has mounted, or with -r a folder and everything in
it. Only a snapshot brings it back.

`+confirmHelp("the file or folder")+`

`+execHelpNote,
			`one object: app_name, project, path (the full path inside the app), recursive, deleted (true).`),
		Example: "  heroctl volumes rm web:/data/old.log --project shop\n  heroctl volumes rm web:/data/cache -r --project shop --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			app, p, ok := splitRemote(args[0])
			if !ok || p == "" {
				return errors.New("name it as <app>:<path>, for example web:/data/old.log")
			}
			retry := fmt.Sprintf("heroctl volumes rm %s --project %s --yes", args[0], project)
			prompt := fmt.Sprintf("Delete file %q on app %q in project %q? Only a snapshot brings it back.", p, app, project)
			if recursive {
				retry += " -r"
				prompt = fmt.Sprintf("Delete folder %q and everything in it on app %q in project %q? Only a snapshot brings it back.", p, app, project)
			}
			noTerminal := fmt.Errorf("deleting %q on app %q in project %q needs confirmation and there is no terminal to ask on; to delete it, run: %s", p, app, project, retry)
			if err := confirmRefusal(cmd, yes(), noTerminal, retry); err != nil {
				return err
			}
			t, err := resolveTarget(cmd.Context(), deps, project, app, p)
			if err != nil {
				return err
			}
			if ok, err := confirmDestructiveWith(cmd, yes(), prompt, noTerminal, retry); err != nil || !ok {
				return err
			}
			flag := ""
			if recursive {
				flag = "-r"
			}
			// The script resolves the folder only: t.rel names the folder, the last part the entry.
			parent := volumeTarget{app: t.app, mount: t.mount, rel: path.Dir(t.rel)}
			if parent.rel == "." {
				parent.rel = ""
			}
			name := path.Base(t.rel)
			if t.rel == "" {
				name = ""
			}
			if err := runVolumeOp(cmd.Context(), deps, project, parent, "delete", []string{name, flag}, strings.NewReader(""), io.Discard); err != nil {
				return err
			}
			if jsonMode(cmd) {
				return writeJSON(cmd, fileRemovedJSON{AppName: app, Project: project, Path: path.Join(t.mount, t.rel), Recursive: recursive, Deleted: true})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s:%s\n", app, path.Join(t.mount, t.rel))
			return nil
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project name (required)")
	c.Flags().BoolVarP(&recursive, "recursive", "r", false, "Delete a folder with everything in it")
	_ = c.MarkFlagRequired("project")
	yes = yesFlag(c, false)
	return markJSON(c)
}
