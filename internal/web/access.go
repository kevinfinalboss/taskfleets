package web

import (
	"context"
	"fmt"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/client"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// roleIn is the user's role for a runbook in a project and folder.
func (s *Server) roleIn(r *http.Request, project, folder string) config.Role {
	return s.Access.RoleFor(userOf(r), project, folder)
}

// roleFor is the user's role for a runbook.
func (s *Server) roleFor(r *http.Request, rb *tfv1.Runbook) config.Role {
	return s.roleIn(r, rb.Namespace, rb.Spec.Folder)
}

// folders maps "namespace/name" of each runbook to its folder, so runs and
// schedules can be checked against the runbook they belong to.
type folders map[string]string

func (s *Server) folders(ctx context.Context, opts ...client.ListOption) (folders, error) {
	var list tfv1.RunbookList
	if err := s.Client.List(ctx, &list, opts...); err != nil {
		return nil, err
	}
	out := make(folders, len(list.Items))
	for _, rb := range list.Items {
		out[rb.Namespace+"/"+rb.Name] = rb.Spec.Folder
	}
	return out, nil
}

// roleForRunbookRef is the role for a runbook by name. A runbook that no
// longer exists counts as being at the root of its project.
func (s *Server) roleForRunbookRef(r *http.Request, f folders, namespace, runbook string) config.Role {
	return s.roleIn(r, namespace, f[namespace+"/"+runbook])
}

// runVisible loads the run's runbook and checks that the user may see the
// run. A run they may not see is reported as missing, so names do not leak.
func (s *Server) runVisible(w http.ResponseWriter, r *http.Request, run *tfv1.Run) (*tfv1.Runbook, config.Role, bool) {
	rb, err := s.runbookOf(r, run)
	if err != nil {
		writeInternal(w, r, err)
		return nil, "", false
	}
	folder := ""
	if rb != nil {
		folder = rb.Spec.Folder
	}
	role := s.roleIn(r, run.Namespace, folder)
	if !role.CanSee() {
		writeError(w, http.StatusNotFound, fmt.Sprintf("run %s/%s does not exist", run.Namespace, run.Name))
		return nil, "", false
	}
	return rb, role, true
}
