package expr

import (
	"context"
	"net/http"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// Head excludes credentials reserved for Core and the request body.
type Head struct {
	Method, Path, RawQuery, RemoteAddr string
	Header                             http.Header
}

// Decision defaults to denial with HTTP 403.
type Decision struct {
	Allowed bool
	Status  int
}

// Check runs only for unresolved branches.
type Check func(context.Context, Head) (Decision, error)

// HTTP binds callbacks to their exact leaves, including repeated checks.
type HTTP struct {
	root   *pb.Permission
	checks map[*pb.Permission]Check
}

// Request creates a leaf for a request condition.
func Request(p *pb.Permission, check Check) HTTP {
	h := HTTP{root: p}
	if check != nil {
		h.checks = map[*pb.Permission]Check{p: check}
	}
	return h
}

// RequestCondition exposes only the sealed accessor to public conditions.
type RequestCondition struct{ value HTTP }

// Seal keeps the descriptor and the evaluator internal.
func Seal(h HTTP) RequestCondition { return RequestCondition{h} }

// request keeps HTTP expressions outside caller.Operand.
func (h RequestCondition) request() HTTP { return h.value }

// RequestTree retrieves an immutable HTTP expression from a public condition.
func RequestTree(c interface{ request() HTTP }) HTTP { return c.request() }

// Descriptor returns the registration tree without callbacks.
func (h HTTP) Descriptor() *pb.Permission { return h.root }

// HasChecks reports whether the route accepts platform credentials.
func (h HTTP) HasChecks() bool { return len(h.checks) != 0 }

// JoinHTTP preserves the association between each check and its descriptor.
func JoinHTTP(all bool, first HTTP, rest []HTTP) HTTP {
	h := HTTP{checks: make(map[*pb.Permission]Check)}
	var children []*pb.Permission
	for _, child := range append([]HTTP{first}, rest...) {
		children = append(children, child.root)
		for p, fn := range child.checks {
			h.checks[p] = fn
		}
	}
	h.root = Group(all, children)
	return h
}

// Authorize evaluates only unresolved checks. A successful public path needs no grant.
func (h HTTP) Authorize(r *http.Request, webUI, own bool) (Decision, bool, error) {
	type outcome struct {
		Decision
		pending, grant bool
	}
	var visit func(*pb.Permission, bool) (outcome, error)
	visit = func(p *pb.Permission, run bool) (outcome, error) {
		var v outcome
		switch n := p.GetNode().(type) {
		case *pb.Permission_Anyone:
			v.Allowed = true
		case *pb.Permission_Request:
			switch n.Request {
			case pb.RequestPermission_REQUEST_PERMISSION_CHECK:
				if !run {
					v.pending = true
					return v, nil
				}
				header := r.Header.Clone()
				for key := range header {
					switch strings.ToLower(key) {
					case "cookie", "proxy-authorization":
						delete(header, key)
					}
					if strings.HasPrefix(strings.ToLower(key), "x-alonabot-") {
						delete(header, key)
					}
				}
				d, err := h.checks[p](r.Context(), Head{r.Method, r.URL.Path, r.URL.RawQuery, r.RemoteAddr, header})
				return outcome{Decision: d}, err
			case pb.RequestPermission_REQUEST_PERMISSION_WEB_UI:
				v.Allowed = webUI
			case pb.RequestPermission_REQUEST_PERMISSION_OWN_PAGE:
				v.Allowed = webUI && own
			}
			v.grant = v.Allowed
		case *pb.Permission_All, *pb.Permission_Any:
			group := p.GetAll()
			all := group != nil
			if !all {
				group = p.GetAny()
			}
			v.Allowed = all
			for _, child := range group.GetChildren() {
				part, err := visit(child, false)
				if part.pending && run {
					part, err = visit(child, true)
				}
				if err != nil {
					return outcome{}, err
				}
				if part.pending {
					v.pending = true
					continue
				}
				if all && !part.Allowed || !all && part.Allowed && !part.grant {
					return part, nil
				}
				if part.Allowed {
					v.Allowed = true
					v.grant = v.grant || part.grant
				} else if part.Status != 0 {
					v.Status = part.Status
				}
			}
			if !all && v.Allowed {
				v.pending = false
			}
		}
		return v, nil
	}
	v, err := visit(h.root, false)
	if v.pending {
		v, err = visit(h.root, true)
	}
	if !v.Allowed && v.Status == 0 {
		v.Status = http.StatusForbidden
	}
	return v.Decision, v.grant, err
}
