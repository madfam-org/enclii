package api

import (
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/assignedprojects"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/middleware"
)

// The assignment signer authenticates only this GET. Keep it separate from
// the console's bearer middleware, which may provision a new local user.
func registerAssignedProjects(router gin.IRoutes, h *Handler) {
	if h == nil || h.config == nil || !h.config.AssignedProjects.Enabled {
		return
	}
	c := h.config
	if c.AuthMode != "oidc" || (c.ExternalIssuer != "" && c.ExternalIssuer != c.OIDCIssuer) {
		logrus.Error("Signed project inventory requires one configured OIDC issuer")
		return
	}

	binding := c.AssignedProjects
	store, _ := h.cache.(assignedprojects.NonceStore)
	handler, err := assignedprojects.New(assignedprojects.Config{
		Issuer: c.OIDCIssuer, Origin: binding.Origin, PublicKey: binding.PublicKey,
		TeamID: binding.TeamID, ProjectIDs: binding.ProjectIDs,
		TrustedProxies: middleware.TrustedProxyPrefixesFromEnv(),
	}, h.repos.DB(), store)
	if err != nil {
		logrus.WithError(err).Error("Signed project inventory not mounted")
		return
	}
	router.GET(assignedprojects.Path, gin.WrapH(handler))
}
