package filters

import (
	"net/http"
	"strings"

	"console-service/pkg/constant"
	"console-service/pkg/server/authz"
	"console-service/pkg/server/request"
	"console-service/pkg/utils/authutil"
	"console-service/pkg/zlog"

	"k8s.io/apiserver/pkg/authentication/user"
)

type namespaceEnforcer struct {
	next        http.Handler
	authorizer  *authz.NamespaceAuthorizer
	adminGroups []string
}

// EnforceNamespaceAccess blocks k8s API calls to namespaces the user cannot access.
func EnforceNamespaceAccess(next http.Handler, authorizer *authz.NamespaceAuthorizer) http.Handler {
	if authorizer == nil {
		return next
	}
	return &namespaceEnforcer{
		next:        next,
		authorizer:  authorizer,
		adminGroups: []string{"platform-admin", "system:masters", "cluster-admin"},
	}
}

func (e *namespaceEnforcer) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	info, ok := request.RequestInfoFrom(req.Context())
	if !ok || !info.IsK8sRequest {
		e.next.ServeHTTP(w, req)
		return
	}

	userInfo, err := userFromHeader(req)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if e.isAdmin(userInfo) {
		e.next.ServeHTTP(w, req)
		return
	}

	// Namespace-scoped request
	if info.Namespace != "" {
		allowed, err := e.authorizer.IsAllowedNamespace(req.Context(), userInfo, info.Namespace)
		if err != nil {
			zlog.Errorf("namespace authorizer error: %v", err)
			http.Error(w, "authorization failed", http.StatusInternalServerError)
			return
		}
		if !allowed {
			http.Error(w, "forbidden: namespace access denied", http.StatusForbidden)
			return
		}
		e.next.ServeHTTP(w, req)
		return
	}

	// Cluster-scoped namespace resource: /api/v1/namespaces/{name}
	if info.Resource == "namespaces" {
		if info.Name == "" {
			http.Error(w, "listing namespaces is not allowed; use /rest/auth/namespaces", http.StatusForbidden)
			return
		}
		allowed, err := e.authorizer.IsAllowedNamespace(req.Context(), userInfo, info.Name)
		if err != nil {
			zlog.Errorf("namespace authorizer error: %v", err)
			http.Error(w, "authorization failed", http.StatusInternalServerError)
			return
		}
		if !allowed {
			http.Error(w, "forbidden: namespace access denied", http.StatusForbidden)
			return
		}
		e.next.ServeHTTP(w, req)
		return
	}

	// Other cluster-scoped resources are blocked by default to avoid cross-namespace exposure.
	http.Error(w, "forbidden: cluster-scoped access is blocked", http.StatusForbidden)
}

func userFromHeader(req *http.Request) (user.Info, error) {
	token := req.Header.Get(constant.OpenFuyaoAuthHeader)
	if !strings.HasPrefix(token, "Bearer ") {
		return nil, http.ErrNoCookie
	}
	token = strings.TrimPrefix(token, "Bearer ")
	return authutil.ExtractUserFromJWT(token)
}

func (e *namespaceEnforcer) isAdmin(info user.Info) bool {
	if info == nil {
		return false
	}
	userGroups := info.GetGroups()
	for _, g := range userGroups {
		for _, admin := range e.adminGroups {
			if g == admin {
				return true
			}
		}
	}
	return false
}
