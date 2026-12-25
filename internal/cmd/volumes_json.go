package cmd

import (
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// The JSON results of the volume commands.

// volumeJSON is one volume, as volumes list shows it.
type volumeJSON struct {
	VolumeID             string  `json:"volume_id"`
	Name                 string  `json:"name"`
	SizeGB               int     `json:"size_gb"`
	Status               *string `json:"status"`
	AttachedDeploymentID *string `json:"attached_deployment_id"`
	MountPath            *string `json:"mount_path"`
	CreatedAt            *string `json:"created_at"`
}

func newVolumeJSON(v client.Volume) volumeJSON {
	return volumeJSON{
		VolumeID: v.ID, Name: v.Name, SizeGB: v.SizeGB, Status: strOrNil(v.Status),
		AttachedDeploymentID: v.AttachedDeploymentID, MountPath: v.MountPath, CreatedAt: strOrNil(v.CreatedAt),
	}
}

// volumeCreatedJSON is the result of volumes create: the volume and its project.
type volumeCreatedJSON struct {
	volumeJSON
	Project string `json:"project"`
}

type volumeDestroyedJSON struct {
	VolumeID  string `json:"volume_id"`
	Name      string `json:"name"`
	Project   string `json:"project"`
	Destroyed bool   `json:"destroyed"`
	// TrashUntil is until when it can be restored; null when it was final.
	TrashUntil *string `json:"trash_until"`
}

type volumeResizedJSON struct {
	VolumeID  string `json:"volume_id"`
	Name      string `json:"name"`
	Project   string `json:"project"`
	OldSizeGB int    `json:"old_size_gb"`
	SizeGB    int    `json:"size_gb"`
	Changed   bool   `json:"changed"`
}

// fileEntryJSON is one entry of volumes ls.
type fileEntryJSON struct {
	Type string `json:"type"`
	// SizeBytes is null for a directory.
	SizeBytes  *int64 `json:"size_bytes"`
	ModifiedAt string `json:"modified_at"`
	Name       string `json:"name"`
	// Path is the full path inside the app.
	Path string `json:"path"`
}

type volumeCopiedJSON struct {
	AppName     string `json:"app_name"`
	Project     string `json:"project"`
	Direction   string `json:"direction"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type fileRemovedJSON struct {
	AppName   string `json:"app_name"`
	Project   string `json:"project"`
	Path      string `json:"path"`
	Recursive bool   `json:"recursive"`
	Deleted   bool   `json:"deleted"`
}

// listEntry is one line of the listing script's output.
type listEntry struct {
	// Kind is the TYPE column: file, dir, link or other.
	Kind     string
	Size     int64
	Modified time.Time
	Name     string
}

// parseListing reads the output of the "list" script; a line that does not parse is
// skipped.
func parseListing(out string) []listEntry {
	var entries []listEntry
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "|", 4)
		if len(parts) != 4 {
			continue
		}
		size, err1 := strconv.ParseInt(parts[1], 10, 64)
		mod, err2 := strconv.ParseInt(parts[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		kind := "file"
		switch parts[0] {
		case "directory":
			kind = "dir"
		case "symbolic link":
			kind = "link"
		case "regular file", "regular empty file":
		default:
			kind = "other"
		}
		entries = append(entries, listEntry{Kind: kind, Size: size, Modified: time.Unix(mod, 0).UTC(), Name: parts[3]})
	}
	return entries
}

// listingJSON is the result of volumes ls: dir is the folder that was listed, as the
// path inside the app.
func listingJSON(dir string, entries []listEntry) []fileEntryJSON {
	out := make([]fileEntryJSON, 0, len(entries))
	for _, e := range entries {
		row := fileEntryJSON{
			Type: e.Kind, ModifiedAt: e.Modified.Format(time.RFC3339), Name: e.Name, Path: path.Join(dir, e.Name),
		}
		if e.Kind != "dir" {
			size := e.Size
			row.SizeBytes = &size
		}
		out = append(out, row)
	}
	return out
}

// snapshotRowJSON is one recovery point of snapshots list.
type snapshotRowJSON struct {
	Name      string `json:"name"`
	SizeBytes *int64 `json:"size_bytes"`
	// Kind is automatic (named auto-...) or manual.
	Kind string `json:"kind"`
}

// snapshotKind is the kind column of snapshots list.
func snapshotKind(name string) string {
	if strings.HasPrefix(name, "auto-") {
		return "automatic"
	}
	return "manual"
}

// snapshotActionJSON is the result of snapshots create (Snapshot, the name the server
// chose), delete and restore.
type snapshotCreatedJSON struct {
	Volume   string `json:"volume"`
	VolumeID string `json:"volume_id"`
	Project  string `json:"project"`
	Snapshot string `json:"snapshot"`
}

type snapshotDeletedJSON struct {
	Volume   string `json:"volume"`
	VolumeID string `json:"volume_id"`
	Project  string `json:"project"`
	Snapshot string `json:"snapshot"`
	Deleted  bool   `json:"deleted"`
}

type snapshotRestoredJSON struct {
	Volume   string `json:"volume"`
	VolumeID string `json:"volume_id"`
	Project  string `json:"project"`
	Snapshot string `json:"snapshot"`
	Restored bool   `json:"restored"`
}

// snapshotPolicyJSON is the result of snapshots schedule, shown or set.
type snapshotPolicyJSON struct {
	Volume     string  `json:"volume"`
	VolumeID   string  `json:"volume_id"`
	Project    string  `json:"project"`
	Configured bool    `json:"configured"`
	Enabled    bool    `json:"enabled"`
	HourUTC    int     `json:"hour_utc"`
	Keep       int     `json:"keep"`
	LastRunAt  *string `json:"last_run_at"`
	LastStatus *string `json:"last_status"`
	LastError  *string `json:"last_error"`
}
