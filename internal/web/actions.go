package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	tfv1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
)

// audit writes one line per action people take, for whoever collects the
// logs. Kubernetes Events on the run tell the same story for kubectl users.
func audit(r *http.Request, action, target, outcome string, kv ...any) {
	args := append([]any{"audit", true, "action", action, "target", target, "outcome", outcome,
		"remote", r.RemoteAddr}, kv...)
	if u := userOf(r); u.Name != "" {
		args = append(args, "user", u.Name)
	}
	logf.FromContext(r.Context()).WithName("audit").Info(action, args...)
	keep(r, action, target, outcome, kv...)
}

func (s *Server) runbookOf(r *http.Request, run *tfv1.Run) (*tfv1.Runbook, error) {
	var rb tfv1.Runbook
	err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: run.Namespace, Name: run.Spec.RunbookRef}, &rb)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rb, nil
}

// canApprove says why the user may not decide on the run, or nil if they may.
func (s *Server) canApprove(user config.User, role config.Role, run *tfv1.Run, rb *tfv1.Runbook) error {
	switch {
	case rb == nil || rb.Spec.Approval == nil || !rb.Spec.Approval.Required:
		return errors.New("this run does not need approval")
	case run.Spec.Approval != nil:
		return errors.New("someone already decided on this run")
	case run.Spec.Cancel != nil || run.Status.Phase.Finished():
		return errors.New("this run is over")
	case user.Name == run.Spec.RequestedBy && !s.Auth.Demo:
		return errors.New("you cannot approve a run you asked for")
	case !role.CanSee():
		return errors.New("you cannot see this run")
	case role != config.RoleAdmin && !slices.Contains(rb.Spec.Approval.Approvers, user.Name):
		return errors.New("only admins and this runbook's approvers can decide")
	}
	return nil
}

// canCancel says why the user may not cancel the run, or nil if they may.
func (s *Server) canCancel(user config.User, role config.Role, run *tfv1.Run) error {
	switch {
	case run.Status.Phase.Finished():
		return errors.New("this run is over")
	case run.Spec.Cancel != nil:
		return errors.New("this run is already being cancelled")
	case role == config.RoleAdmin:
		return nil
	case role == config.RoleOperator && user.Name == run.Spec.RequestedBy:
		return nil
	}
	return errors.New("you can cancel only runs you started")
}

type decideRequest struct {
	Comment string `json:"comment"`
}

func (s *Server) decide(approved bool) http.HandlerFunc {
	action := "reject"
	if approved {
		action = "approve"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var req decideRequest
		if !readJSON(w, r, &req) {
			return
		}
		req.Comment = strings.TrimSpace(req.Comment)
		if len(req.Comment) > 1000 {
			writeError(w, http.StatusBadRequest, "keep the comment under 1000 characters")
			return
		}
		if !approved && req.Comment == "" {
			writeError(w, http.StatusBadRequest, "say why you are rejecting it")
			return
		}
		run, ok := s.run(w, r)
		if !ok {
			return
		}
		rb, role, ok := s.runVisible(w, r, run)
		if !ok {
			return
		}
		target := run.Namespace + "/" + run.Name
		user := userOf(r)
		if err := s.canApprove(user, role, run, rb); err != nil {
			audit(r, action, target, "denied", "why", err.Error())
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		// the lock makes a second, simultaneous decision fail instead of
		// overwriting the first
		patch := client.MergeFromWithOptions(run.DeepCopy(), client.MergeFromWithOptimisticLock{})
		run.Spec.Approval = &tfv1.Decision{
			Approved: approved, By: user.Name, At: metav1.Now(), Comment: req.Comment,
		}
		if err := s.Client.Patch(r.Context(), run, patch); err != nil {
			if apierrors.IsConflict(err) || apierrors.IsInvalid(err) {
				writeError(w, http.StatusConflict, "someone decided on this run first; reload to see it")
				return
			}
			writeInternal(w, r, err)
			return
		}
		audit(r, action, target, "ok", "comment", req.Comment)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	run, ok := s.run(w, r)
	if !ok {
		return
	}
	_, role, ok := s.runVisible(w, r, run)
	if !ok {
		return
	}
	target := run.Namespace + "/" + run.Name
	user := userOf(r)
	if err := s.canCancel(user, role, run); err != nil {
		audit(r, "cancel", target, "denied", "why", err.Error())
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	patch := client.MergeFromWithOptions(run.DeepCopy(), client.MergeFromWithOptimisticLock{})
	run.Spec.Cancel = &tfv1.CancelRequest{By: user.Name, At: metav1.Now()}
	if err := s.Client.Patch(r.Context(), run, patch); err != nil {
		if apierrors.IsConflict(err) || apierrors.IsInvalid(err) {
			writeError(w, http.StatusConflict, "the run changed meanwhile; reload and try again")
			return
		}
		writeInternal(w, r, err)
		return
	}
	audit(r, "cancel", target, "ok")
	w.WriteHeader(http.StatusNoContent)
}

// Approval is a run waiting for a decision.
type Approval struct {
	RunSummary
	Params     map[string]string `json:"params"`
	CanApprove bool              `json:"canApprove"`
	Why        string            `json:"why,omitempty"`
}

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) {
	var list tfv1.RunList
	if err := s.Client.List(r.Context(), &list); err != nil {
		writeInternal(w, r, err)
		return
	}
	user := userOf(r)
	runbooks := map[string]*tfv1.Runbook{}
	out := []Approval{}
	for i := range list.Items {
		run := &list.Items[i]
		if run.Status.Phase != tfv1.RunAwaitingApproval || run.Spec.Approval != nil {
			continue
		}
		key := run.Namespace + "/" + run.Spec.RunbookRef
		rb, seen := runbooks[key]
		if !seen {
			var err error
			if rb, err = s.runbookOf(r, run); err != nil {
				writeInternal(w, r, err)
				return
			}
			runbooks[key] = rb
		}
		folder := ""
		if rb != nil {
			folder = rb.Spec.Folder
		}
		role := s.roleIn(r, run.Namespace, folder)
		if !role.CanSee() {
			continue
		}
		a := Approval{RunSummary: summarizeRun(run), Params: run.Spec.Params}
		if a.Params == nil {
			a.Params = map[string]string{}
		}
		if err := s.canApprove(user, role, run, rb); err != nil {
			a.Why = err.Error()
		} else {
			a.CanApprove = true
		}
		out = append(out, a)
	}
	// oldest first: they have waited longest
	slices.SortFunc(out, func(a, b Approval) int { return a.CreatedAt.Compare(b.CreatedAt) })
	writeJSON(w, http.StatusOK, out)
}

// ScheduleSummary is a schedule as the UI shows it.
type ScheduleSummary struct {
	Namespace         string            `json:"namespace"`
	Name              string            `json:"name"`
	Runbook           string            `json:"runbook"`
	Cron              string            `json:"cron"`
	TimeZone          string            `json:"timeZone"`
	Params            map[string]string `json:"params"`
	Suspended         bool              `json:"suspended"`
	ConcurrencyPolicy string            `json:"concurrencyPolicy"`
	LastScheduleTime  *time.Time        `json:"lastScheduleTime,omitempty"`
	NextScheduleTime  *time.Time        `json:"nextScheduleTime,omitempty"`
	LastRunName       string            `json:"lastRunName,omitempty"`
	Message           string            `json:"message,omitempty"`
	CanManage         bool              `json:"canManage"`
}

func (s *Server) schedules(r *http.Request, opts ...client.ListOption) ([]ScheduleSummary, error) {
	var list tfv1.ScheduleList
	if err := s.Client.List(r.Context(), &list, opts...); err != nil {
		return nil, err
	}
	f, err := s.folders(r.Context(), opts...)
	if err != nil {
		return nil, err
	}
	out := make([]ScheduleSummary, 0, len(list.Items))
	for _, sc := range list.Items {
		role := s.roleForRunbookRef(r, f, sc.Namespace, sc.Spec.RunbookRef)
		if !role.CanSee() {
			continue
		}
		zone := sc.Spec.TimeZone
		if zone == "" {
			zone = "UTC"
		}
		p := sc.Spec.Params
		if p == nil {
			p = map[string]string{}
		}
		out = append(out, ScheduleSummary{
			Namespace:         sc.Namespace,
			Name:              sc.Name,
			Runbook:           sc.Spec.RunbookRef,
			Cron:              sc.Spec.Cron,
			TimeZone:          zone,
			Params:            p,
			Suspended:         sc.Spec.Suspend,
			ConcurrencyPolicy: string(sc.Spec.ConcurrencyPolicy),
			LastScheduleTime:  timePtr(sc.Status.LastScheduleTime),
			NextScheduleTime:  timePtr(sc.Status.NextScheduleTime),
			LastRunName:       sc.Status.LastRunName,
			Message:           sc.Status.Message,
			CanManage:         role == config.RoleAdmin,
		})
	}
	slices.SortFunc(out, func(a, b ScheduleSummary) int {
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	return out, nil
}

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	out, err := s.schedules(r)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) suspend(suspend bool) http.HandlerFunc {
	action := "resume"
	if suspend {
		action = "suspend"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		target := r.PathValue("ns") + "/" + r.PathValue("name")
		var sc tfv1.Schedule
		if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: r.PathValue("ns"), Name: r.PathValue("name")}, &sc); err != nil {
			if apierrors.IsNotFound(err) {
				writeError(w, http.StatusNotFound, "schedule "+target+" does not exist")
			} else {
				writeInternal(w, r, err)
			}
			return
		}
		f, err := s.folders(r.Context(), client.InNamespace(sc.Namespace))
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		role := s.roleForRunbookRef(r, f, sc.Namespace, sc.Spec.RunbookRef)
		if !role.CanSee() {
			writeError(w, http.StatusNotFound, "schedule "+target+" does not exist")
			return
		}
		if role != config.RoleAdmin {
			audit(r, action, target, "denied")
			writeError(w, http.StatusForbidden, "only admins can pause or resume schedules")
			return
		}
		patch := client.MergeFrom(sc.DeepCopy())
		sc.Spec.Suspend = suspend
		if err := s.Client.Patch(r.Context(), &sc, patch); err != nil {
			writeInternal(w, r, err)
			return
		}
		audit(r, action, target, "ok")
		w.WriteHeader(http.StatusNoContent)
	}
}
