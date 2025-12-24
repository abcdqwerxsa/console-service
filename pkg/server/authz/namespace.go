package authz

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/client-go/kubernetes"
)

// NamespaceAuthorizer resolves which namespaces a user is allowed to access
// by inspecting RoleBindings. Results are cached for a short TTL to avoid
// repeated list calls on every request.
type NamespaceAuthorizer struct {
	client kubernetes.Interface
	cache  *namespaceCache
	ttl    time.Duration
}

// NewNamespaceAuthorizer creates a NamespaceAuthorizer with a default TTL.
func NewNamespaceAuthorizer(client kubernetes.Interface) *NamespaceAuthorizer {
	return &NamespaceAuthorizer{
		client: client,
		cache:  newNamespaceCache(),
		ttl:    time.Minute,
	}
}

// AllowedNamespaceNames returns the list of namespace names the user can access.
func (a *NamespaceAuthorizer) AllowedNamespaceNames(ctx context.Context, info user.Info) ([]string, error) {
	if a == nil || a.client == nil {
		return nil, errors.New("namespace authorizer is not initialized")
	}
	if info == nil || info.GetName() == "" {
		return nil, errors.New("user info is empty")
	}

	key := cacheKey(info)
	if names, ok := a.cache.get(key); ok {
		return names, nil
	}

	names, err := a.resolveNamespaces(ctx, info)
	if err != nil {
		return nil, err
	}
	a.cache.set(key, names, a.ttl)
	return names, nil
}

// AllowedNamespaces returns detailed namespace objects filtered by authorization.
func (a *NamespaceAuthorizer) AllowedNamespaces(ctx context.Context, info user.Info) ([]corev1.Namespace, error) {
	names, err := a.AllowedNamespaceNames(ctx, info)
	if err != nil {
		return nil, err
	}
	allowed := sets.NewString(names...)

	nsList, err := a.client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	filtered := make([]corev1.Namespace, 0, len(names))
	for _, ns := range nsList.Items {
		if allowed.Has(ns.Name) {
			filtered = append(filtered, ns)
		}
	}

	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Name < filtered[j].Name })
	return filtered, nil
}

// IsAllowedNamespace checks whether the user can access the given namespace.
func (a *NamespaceAuthorizer) IsAllowedNamespace(ctx context.Context, info user.Info, namespace string) (bool, error) {
	if namespace == "" {
		return false, errors.New("namespace is empty")
	}
	names, err := a.AllowedNamespaceNames(ctx, info)
	if err != nil {
		return false, err
	}
	for _, ns := range names {
		if ns == namespace {
			return true, nil
		}
	}
	return false, nil
}

func (a *NamespaceAuthorizer) resolveNamespaces(ctx context.Context, info user.Info) ([]string, error) {
	rbList, err := a.client.RbacV1().RoleBindings("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	allowed := sets.NewString()
	for _, rb := range rbList.Items {
		if rb.Namespace == "" {
			continue
		}
		if subjectsMatchUser(rb.Subjects, info) {
			allowed.Insert(rb.Namespace)
		}
	}

	names := allowed.List()
	sort.Strings(names)
	return names, nil
}

func subjectsMatchUser(subjects []rbacv1.Subject, info user.Info) bool {
	if info == nil {
		return false
	}
	userName := info.GetName()
	userGroups := sets.NewString(info.GetGroups()...)

	for _, sub := range subjects {
		switch sub.Kind {
		case rbacv1.UserKind:
			if sub.Name == userName {
				return true
			}
		case rbacv1.GroupKind:
			if userGroups.Has(sub.Name) {
				return true
			}
		}
	}
	return false
}

func cacheKey(info user.Info) string {
	var b strings.Builder
	b.WriteString(info.GetName())
	b.WriteString("|")
	groups := info.GetGroups()
	sort.Strings(groups)
	b.WriteString(strings.Join(groups, ","))
	return b.String()
}

type namespaceCache struct {
	mu    sync.Mutex
	items map[string]cachedNamespaces
}

type cachedNamespaces struct {
	names   []string
	expires time.Time
}

func newNamespaceCache() *namespaceCache {
	return &namespaceCache{items: make(map[string]cachedNamespaces)}
}

func (c *namespaceCache) get(key string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.expires) {
		delete(c.items, key)
		return nil, false
	}

	namesCopy := make([]string, len(entry.names))
	copy(namesCopy, entry.names)
	return namesCopy, true
}

func (c *namespaceCache) set(key string, names []string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	namesCopy := make([]string, len(names))
	copy(namesCopy, names)
	c.items[key] = cachedNamespaces{names: namesCopy, expires: time.Now().Add(ttl)}
}
