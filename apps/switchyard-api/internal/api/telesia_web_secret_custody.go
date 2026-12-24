package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

const (
	telesiaProject           = "telesia"
	telesiaWebAuthObjectName = "telesia-web-secrets"
	telesiaWebObjectPath     = "/api/v1/namespaces/telesia/secrets/telesia-web-secrets"
	telesiaESOPath           = "/apis/external-secrets.io/v1beta1/namespaces/telesia/externalsecrets/telesia-web-secrets"
	telesiaMetadataMedia     = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1"
	telesiaMetadataLimit     = 320 << 10
)

var errTelesiaCustodyUnverified = errors.New("Telesia web Secret ownership could not be verified")

// Decode only the identifiers needed to classify ownership. Annotations and
// labels, including legacy last-applied data, are outside this projection.
type telesiaObjectMetadata struct {
	Name            string                  `json:"name"`
	Namespace       string                  `json:"namespace"`
	UID             string                  `json:"uid"`
	OwnerReferences []metav1.OwnerReference `json:"ownerReferences"`
	DeletionTime    *metav1.Time            `json:"deletionTimestamp"`
}

// ReadTelesiaWebSecretCustody exposes a fixed read. It never returns a
// Kubernetes object or I/O diagnostic and offers no apply or selector mode.
func (h *Handler) ReadTelesiaWebSecretCustody(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery ||
		c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request selectors and body are unsupported"})
		return
	}
	if h.repos == nil || h.repos.Projects == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errTelesiaCustodyUnverified.Error()})
		return
	}
	project, err := h.repos.Projects.GetBySlug(telesiaProject)
	if err != nil || project == nil || project.Slug != telesiaProject {
		c.JSON(http.StatusNotFound, gin.H{"error": "project unavailable"})
		return
	}
	if !h.enforceUserProjectAccess(c, project.ID) {
		return
	}
	if h.k8sClient == nil || h.k8sClient.Config() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errTelesiaCustodyUnverified.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	state, err := readTelesiaWebSecretCustody(ctx, h.k8sClient.Config())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errTelesiaCustodyUnverified.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ownership": state})
}

func readTelesiaWebSecretCustody(ctx context.Context, config *rest.Config) (string, error) {
	base, err := url.Parse(config.Host)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return "", errTelesiaCustodyUnverified
	}
	httpClient, err := rest.HTTPClientFor(config)
	if err != nil {
		return "", errTelesiaCustodyUnverified
	}
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	targetMetadata, err := readTelesiaObjectMetadata(ctx, &client, base.JoinPath(telesiaWebObjectPath), "", "secrets")
	if err != nil {
		return "", err
	}
	if targetMetadata == nil {
		return "absent", nil
	}
	if len(targetMetadata.OwnerReferences) == 0 {
		return "unowned", nil
	}
	owner := targetMetadata.OwnerReferences[0]
	if len(targetMetadata.OwnerReferences) != 1 || owner.Controller == nil || !*owner.Controller ||
		owner.Kind != "ExternalSecret" || owner.Name != telesiaWebAuthObjectName || owner.UID == "" ||
		(owner.APIVersion != "external-secrets.io/v1" && owner.APIVersion != "external-secrets.io/v1beta1") {
		return "other_owner", nil
	}
	current, err := readTelesiaObjectMetadata(ctx, &client, base.JoinPath(telesiaESOPath), "external-secrets.io", "externalsecrets")
	if err != nil {
		return "", err
	}
	if current == nil || current.UID != string(owner.UID) {
		return "other_owner", nil
	}
	return "external_secret_owned", nil
}

func readTelesiaObjectMetadata(ctx context.Context, client *http.Client, endpoint *url.URL, group, resource string) (*telesiaObjectMetadata, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, errTelesiaCustodyUnverified
	}
	req.Header.Set("Accept", telesiaMetadataMedia)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errTelesiaCustodyUnverified
	}
	defer resp.Body.Close()

	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound) {
		return nil, errTelesiaCustodyUnverified
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, telesiaMetadataLimit+1))
	if err != nil || len(body) > telesiaMetadataLimit {
		return nil, errTelesiaCustodyUnverified
	}
	if resp.StatusCode == http.StatusNotFound {
		var status metav1.Status
		if json.Unmarshal(body, &status) != nil || status.Kind != "Status" || status.APIVersion != "v1" ||
			status.Code != http.StatusNotFound || status.Reason != metav1.StatusReasonNotFound || status.Details == nil ||
			status.Details.Group != group || status.Details.Kind != resource || status.Details.Name != telesiaWebAuthObjectName {
			return nil, errTelesiaCustodyUnverified
		}
		return nil, nil
	}

	// The API server uses application/json for both ordinary and partial
	// responses. Validate the returned GVK and reject any extra object fields.
	var envelope struct {
		metav1.TypeMeta
		Metadata json.RawMessage `json:"metadata"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&envelope) != nil || envelope.Kind != "PartialObjectMetadata" || envelope.APIVersion != "meta.k8s.io/v1" ||
		decoder.Decode(new(struct{})) != io.EOF {
		return nil, errTelesiaCustodyUnverified
	}
	var metadata telesiaObjectMetadata
	if json.Unmarshal(envelope.Metadata, &metadata) != nil || metadata.Name != telesiaWebAuthObjectName ||
		metadata.Namespace != telesiaProject || metadata.UID == "" || metadata.DeletionTime != nil {
		return nil, errTelesiaCustodyUnverified
	}
	return &metadata, nil
}
