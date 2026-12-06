package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/packages/cli/internal/client"
	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/spf13/cobra"
)

// Closed mirrors of the three read-only inert-materialization responses.
// Decoding into them drops any field the contract does not name.
type januaInertAuthority struct {
	ID                       uuid.UUID `json:"id"`
	ProjectID                uuid.UUID `json:"project_id"`
	EnvironmentID            uuid.UUID `json:"environment_id"`
	RepositoryRegistrationID uuid.UUID `json:"repository_registration_id"`
	HeldIntentID             uuid.UUID `json:"held_intent_id"`
	HeldServiceID            uuid.UUID `json:"held_service_id"`
	Profile                  string    `json:"profile"`
	NamespaceUID             string    `json:"namespace_uid"`
	DeploymentUID            string    `json:"deployment_uid"`
	APIServiceUID            string    `json:"api_service_uid"`
	RedisDeploymentUID       string    `json:"redis_deployment_uid"`
	RedisServiceUID          string    `json:"redis_service_uid"`
	ApplicationUID           string    `json:"application_uid"`
	AppProjectUID            string    `json:"app_project_uid"`
	SourceRevision           string    `json:"source_revision"`
	SourceSHA256             string    `json:"source_sha256"`
	PlanSHA256               string    `json:"plan_sha256"`
	ActivationHeld           bool      `json:"activation_held"`
	ActiveServiceRegistered  bool      `json:"active_service_registered"`
	Native043BindingProven   bool      `json:"native_043_binding_proven"`
	ObservedAt               string    `json:"observed_at"`
}

type januaInertStatus struct {
	Schema           string              `json:"schema"`
	Authority        januaInertAuthority `json:"authority"`
	RuntimeQualified bool                `json:"runtime_qualified"`
}

type januaInertDiagnostic struct {
	JournalState string `json:"journal_state"`
	Objects      []struct {
		Kind            string `json:"kind"`
		Namespace       string `json:"namespace"`
		Name            string `json:"name"`
		ReceiptRecorded bool   `json:"receipt_recorded"`
		Observation     string `json:"observation"`
		CreateHistory   string `json:"create_history,omitempty"`
	} `json:"objects"`
}

type januaRetirementRow struct {
	Ordinal         int      `json:"ordinal"`
	Kind            string   `json:"kind"`
	Namespace       string   `json:"namespace"`
	Name            string   `json:"name"`
	Observation     string   `json:"observation"`
	Deleting        *bool    `json:"deleting"`
	Finalizers      *int     `json:"finalizers"`
	OwnerReferences *int     `json:"owner_references"`
	Ready           bool     `json:"ready"`
	Blockers        []string `json:"blockers"`
	Application     *struct {
		OperationInFlight    bool `json:"operation_in_flight"`
		AutomatedSync        bool `json:"automated_sync"`
		HistoryEntries       *int `json:"history_entries"`
		DeclaredResources    *int `json:"declared_resources"`
		ResourcesSynced      *int `json:"resources_synced"`
		ResourcesWithHealth  *int `json:"resources_with_health"`
		ResourcesSyncUnknown *int `json:"resources_sync_unknown"`
		GitOpsParentPresent  bool `json:"gitops_parent_present"`
	} `json:"application,omitempty"`
	Service *struct {
		Slices          *int  `json:"slices"`
		SlicesOwned     *int  `json:"slices_owned"`
		SliceAddresses  *int  `json:"slice_addresses"`
		UnverifiedOwner *bool `json:"unverified_owner"`
	} `json:"service,omitempty"`
	Deployment *struct {
		SpecReplicas   *int `json:"spec_replicas"`
		StatusReplicas *struct {
			Replicas  int `json:"replicas"`
			Ready     int `json:"ready"`
			Available int `json:"available"`
			Updated   int `json:"updated"`
		} `json:"status_replicas"`
		ReplicaSetsOwned *int  `json:"replicasets_owned"`
		ReplicaSetsIdle  *bool `json:"replicasets_idle"`
		PodsSelected     *int  `json:"pods_selected"`
		HPAsTargeting    *int  `json:"hpas_targeting"`
		PVCsReferenced   *int  `json:"pvcs_referenced"`
	} `json:"deployment,omitempty"`
	AppProject *struct {
		ApplicationsReferencing *int  `json:"applications_referencing"`
		OnlyHeldApplication     *bool `json:"only_held_application"`
		ProjectionMatches       bool  `json:"projection_matches"`
	} `json:"app_project,omitempty"`
}

type januaRetirementPreflight struct {
	Schema               string               `json:"schema"`
	OperationID          uuid.UUID            `json:"operation_id"`
	JournalState         string               `json:"journal_state"`
	Fingerprint          string               `json:"fingerprint_sha256"`
	ObservedAt           string               `json:"observed_at"`
	ExpiresAt            string               `json:"expires_at"`
	Ready                bool                 `json:"ready"`
	RetirementAuthorized bool                 `json:"retirement_authorized"`
	DeleteCapability     bool                 `json:"delete_capability"`
	Rows                 []januaRetirementRow `json:"rows"`
	Guards               struct {
		NamespaceOwned           bool     `json:"namespace_owned"`
		NamespaceUIDBound        bool     `json:"namespace_uid_bound"`
		BaselineExactOwned       bool     `json:"baseline_exact_owned"`
		BaselineUIDBound         bool     `json:"baseline_uid_bound"`
		SignatureAdmissionLabel  bool     `json:"signature_admission_label"`
		Pods                     *int     `json:"pods"`
		Jobs                     *int     `json:"jobs"`
		CronJobs                 *int     `json:"cronjobs"`
		StatefulSets             *int     `json:"statefulsets"`
		DaemonSets               *int     `json:"daemonsets"`
		AdmissionPolicyReadable  bool     `json:"admission_policy_readable"`
		AdmissionBindingReadable bool     `json:"admission_binding_readable"`
		Ready                    bool     `json:"ready"`
		Blockers                 []string `json:"blockers"`
	} `json:"guards"`
}

var (
	januaInertObservations = map[string]bool{"absent": true, "unreadable": true, "unretained_match": true,
		"unretained_mismatch": true, "retained_match": true, "retained_mismatch": true}
	januaInertJournalStates = map[string]bool{"prepared": true, "confirmed": true}
	januaInertFingerprint   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	januaRetirementOrder    = []string{"Application/argocd/janua-staging", "Service/janua-staging/janua-api-staging",
		"Deployment/janua-staging/janua-api-staging", "Service/janua-staging/janua-staging-redis",
		"Deployment/janua-staging/janua-staging-redis", "AppProject/argocd/janua-staging"}
)

const januaInertResponseLimit = 65536

func newJanuaStagingInertCommand(cfg *config.Config) *cobra.Command {
	var project string
	var jsonOut bool
	cmd := &cobra.Command{Use: "staging-inert", Short: "Read a held inert Janua staging operation; never create, retire or activate", Args: cobra.NoArgs}
	cmd.PersistentFlags().StringVar(&project, "project", "", "Fixed project: janua")
	cmd.PersistentFlags().BoolVar(&jsonOut, "json", false, "Print only the closed JSON")
	read := func(use, short, suffix string, emit func(*cobra.Command, []byte, uuid.UUID, bool) error) *cobra.Command {
		return &cobra.Command{Use: use + " OPERATION_UUID", Short: short, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[0])
			if project != "janua" || err != nil || id == uuid.Nil || id.String() != args[0] {
				return fmt.Errorf("--project janua and canonical operation UUID are required")
			}
			token := cfg.APIToken
			if token == "" && cfg.Credentials != nil {
				token = cfg.Credentials.AccessToken
			}
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("existing platform operator login required")
			}
			path := "/v1/admin/projects/janua/environments/staging/inert-materialization/" + id.String() + suffix
			raw, err := client.NewAPIClient(cfg.APIEndpoint, token).GetRaw(cmd.Context(), path)
			if err != nil {
				return januaInertReadError(err)
			}
			if len(raw) > januaInertResponseLimit {
				return fmt.Errorf("closed inert response unavailable; nothing changed")
			}
			return emit(cmd, raw, id, jsonOut)
		}}
	}
	cmd.AddCommand(read("status", "Re-verify the confirmed held objects; no runtime qualification", "", emitJanuaInertStatus))
	cmd.AddCommand(read("diagnostic", "Show retained history and current named reads of the six objects", "/diagnostic", emitJanuaInertDiagnostic))
	cmd.AddCommand(read("retirement-preflight", "Read-only retirement evidence and fingerprint; authorizes nothing", "/retirement-preflight", emitJanuaRetirementPreflight))
	return cmd
}

// januaInertReadError never echoes a server or proxy body.
func januaInertReadError(err error) error {
	var apiErr client.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("inert operation not found for this operator; nothing changed")
		case http.StatusConflict:
			return fmt.Errorf("inert operation unconfirmed; inspect the same operation UUID; nothing changed")
		case http.StatusServiceUnavailable:
			return fmt.Errorf("inert operation adapter unavailable; nothing changed")
		}
	}
	return fmt.Errorf("inert operation read unavailable; nothing changed")
}

func emitJanuaInertStatus(cmd *cobra.Command, raw []byte, id uuid.UUID, jsonOut bool) error {
	var status januaInertStatus
	if json.Unmarshal(raw, &status) != nil || status.Schema != "enclii-janua-inert-native-observation-v1" ||
		status.Authority.ID != id || !status.Authority.ActivationHeld || status.Authority.ActiveServiceRegistered ||
		status.Authority.Native043BindingProven || status.RuntimeQualified {
		return fmt.Errorf("closed inert status unavailable; no activation authority")
	}
	if jsonOut {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(status)
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Held objects confirmed: %s\nPlan SHA256: %s\nObserved at: %s\nActivation held; runtime not qualified.\n",
		status.Authority.ID, status.Authority.PlanSHA256, status.Authority.ObservedAt)
	return err
}

func emitJanuaInertDiagnostic(cmd *cobra.Command, raw []byte, _ uuid.UUID, jsonOut bool) error {
	var diagnostic januaInertDiagnostic
	if json.Unmarshal(raw, &diagnostic) != nil || !januaInertJournalStates[diagnostic.JournalState] || len(diagnostic.Objects) != 6 {
		return fmt.Errorf("closed inert diagnostic unavailable; nothing changed")
	}
	for _, object := range diagnostic.Objects {
		if !januaInertObservations[object.Observation] {
			return fmt.Errorf("closed inert diagnostic unavailable; nothing changed")
		}
	}
	if jsonOut {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(diagnostic)
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Journal: %s\n", diagnostic.JournalState); err != nil {
		return err
	}
	for _, object := range diagnostic.Objects {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s/%s: %s receipt=%t\n", object.Kind, object.Namespace, object.Name, object.Observation, object.ReceiptRecorded); err != nil {
			return err
		}
	}
	return nil
}

func emitJanuaRetirementPreflight(cmd *cobra.Command, raw []byte, id uuid.UUID, jsonOut bool) error {
	var preflight januaRetirementPreflight
	refused := fmt.Errorf("closed retirement preflight unavailable; nothing authorized")
	if json.Unmarshal(raw, &preflight) != nil || preflight.Schema != "enclii-janua-inert-retirement-preflight-v1" ||
		preflight.OperationID != id || !januaInertJournalStates[preflight.JournalState] ||
		!januaInertFingerprint.MatchString(preflight.Fingerprint) || preflight.RetirementAuthorized || preflight.DeleteCapability ||
		len(preflight.Rows) != len(januaRetirementOrder) {
		return refused
	}
	for i, row := range preflight.Rows {
		if row.Ordinal != i+1 || row.Kind+"/"+row.Namespace+"/"+row.Name != januaRetirementOrder[i] || !januaInertObservations[row.Observation] ||
			(row.Ready && len(row.Blockers) != 0) || (preflight.Ready && !row.Ready) {
			return refused
		}
	}
	if preflight.Ready && !preflight.Guards.Ready {
		return refused
	}
	if jsonOut {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(preflight)
	}
	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "Ready: %t\nFingerprint: %s\nObserved at: %s\nExpires at: %s\nRetirement authorized: false; this read deletes nothing.\n",
		preflight.Ready, preflight.Fingerprint, preflight.ObservedAt, preflight.ExpiresAt); err != nil {
		return err
	}
	for _, row := range preflight.Rows {
		if _, err := fmt.Fprintf(out, "%d %s %s/%s: %s ready=%t blockers=%s\n", row.Ordinal, row.Kind, row.Namespace, row.Name,
			row.Observation, row.Ready, strings.Join(row.Blockers, ",")); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "guards: ready=%t blockers=%s\n", preflight.Guards.Ready, strings.Join(preflight.Guards.Blockers, ","))
	return err
}
