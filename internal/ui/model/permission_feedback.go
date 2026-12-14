package model

import "github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"

// permissionDenyFeedback is implemented by workspaces that can carry a
// comment alongside a deny. The base Workspace interface predates it, so the
// UI feature-detects instead of widening that interface.
type permissionDenyFeedback interface {
	PermissionDenyWithFeedback(perm permission.PermissionRequest, feedback string) bool
}

// denyPermission records a denial, attaching the user's comment when the
// workspace supports it so the denied tool can return the reason to the
// model.
func (m *UI) denyPermission(perm permission.PermissionRequest, feedback string) {
	if feedback != "" {
		if fb, ok := m.com.Workspace.(permissionDenyFeedback); ok {
			fb.PermissionDenyWithFeedback(perm, feedback)
			return
		}
	}
	m.com.Workspace.PermissionDeny(perm)
}
