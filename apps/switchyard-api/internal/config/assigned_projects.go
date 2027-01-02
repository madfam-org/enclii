package config

import "github.com/spf13/viper"

// AssignedProjectsConfig pins one trusted signer, API origin and team.
// ProjectIDs is a comma-separated list of canonical project UUIDs.
type AssignedProjectsConfig struct {
	Enabled    bool
	Origin     string
	PublicKey  string
	TeamID     string
	ProjectIDs string
}

func loadAssignedProjectsConfig() AssignedProjectsConfig {
	return AssignedProjectsConfig{
		Enabled:    viper.GetString("assigned-projects-enabled") == "true",
		Origin:     viper.GetString("assigned-projects-origin"),
		PublicKey:  viper.GetString("assigned-projects-public-key"),
		TeamID:     viper.GetString("assigned-projects-team-id"),
		ProjectIDs: viper.GetString("assigned-projects-project-ids"),
	}
}
