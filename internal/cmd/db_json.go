package cmd

import (
	"time"

	"github.com/Infra-Heroes/heroctl/internal/client"
	"github.com/Infra-Heroes/heroctl/internal/managed"
)

// The JSON results of db list and db destroy. Built field by field:
// a client.Deployment carries the environment, which holds the database password.

// databaseJSON is one managed database of db list.
type databaseJSON struct {
	Name         string  `json:"name"`
	DeploymentID *string `json:"deployment_id"`
	Engine       string  `json:"engine"`
	ForApp       *string `json:"for_app"`
	Status       *string `json:"status"`
	Image        *string `json:"image"`
}

func newDatabaseJSON(d client.Deployment) databaseJSON {
	return databaseJSON{
		Name: d.AppName, DeploymentID: strOrNil(d.ID), Engine: d.Labels[managed.LabelEngine],
		ForApp: strOrNil(d.Labels[managed.LabelFor]), Status: strOrNil(d.Status), Image: strOrNil(d.Image),
	}
}

// destroyReport is what destroyDatabase removed.
type destroyReport struct {
	// Volume is the name of the database's volume, nil when none was found.
	Volume        *string
	VolumeDeleted bool
	// SecretsDeleted are the keys of the secrets that were deleted.
	SecretsDeleted []string
	// Warnings are the texts of the warnings it printed.
	Warnings []string
	// TrashUntil is until when all of it can be restored; zero when it was final.
	TrashUntil time.Time
}

// databaseDestroyedJSON is the result of db destroy.
type databaseDestroyedJSON struct {
	Database          string   `json:"database"`
	Project           string   `json:"project"`
	DeploymentDeleted bool     `json:"deployment_deleted"`
	Volume            *string  `json:"volume"`
	VolumeDeleted     bool     `json:"volume_deleted"`
	SecretsDeleted    []string `json:"secrets_deleted"`
	Warnings          []string `json:"warnings"`
	TrashUntil        *string  `json:"trash_until"`
}

func newDatabaseDestroyed(database, project string, r destroyReport) databaseDestroyedJSON {
	return databaseDestroyedJSON{
		Database: database, Project: project, DeploymentDeleted: true, Volume: r.Volume, VolumeDeleted: r.VolumeDeleted,
		SecretsDeleted: append([]string{}, r.SecretsDeleted...), Warnings: append([]string{}, r.Warnings...), TrashUntil: timeOrNil(r.TrashUntil),
	}
}
