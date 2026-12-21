package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/team"
)

// fleetParam is the one query key that names a fleet, in every route that
// serves one and in the address the page itself builds (web/js/fleet.js). The
// fleet lives there and nowhere else: there is no server-side "current fleet"
// one tab could change under another.
const fleetParam = "fleet"

// ErrOrchestratorTaken is a pin refused because the session is already
// another fleet's orchestrator: one session leading two fleets would read two
// boards. The route answers it with 409, the reason in the body.
var ErrOrchestratorTaken = errors.New("the session is another fleet's orchestrator")

// FleetDeps are the capabilities that differ from one fleet to the next: its
// board, its documentation, where a new card goes, its orchestrator pin and
// its orchestrator wizard. Each field means what the Deps field of the same
// name means, for that fleet.
type FleetDeps struct {
	TeamAgent              func(context.Context, int, team.Request) bool
	Team                   TeamFunc
	Transfer               TransferFunc
	Previous               func(string) []string
	BoardDir               string
	DocsRoots              []string
	CreateCard             func(card board.NewCard) (string, error)
	SetOrchestratorSession func(id string) error
	OrchestratorPreview    func(lang string) (orchestrator.Preview, error)
	Appoint                func(ctx context.Context, req orchestrator.Request) (orchestrator.Result, error)
	// StartWork means what the Deps field of the same name means, for this
	// fleet: one dispatcher per fleet holds the lock that keeps two hands from
	// starting two sessions for one card.
	StartWork func(ctx context.Context, w orchestrator.Work) (orchestrator.Result, error)

	// SendToSession and CleanupSession mean what the Deps fields of the same
	// name mean, for this fleet: reaching a session, and putting one out, is
	// the business of the fleet the card belongs to.
	SendToSession  func(ctx context.Context, session, text string) error
	CleanupSession func(ctx context.Context, a orchestrator.Accepted) (orchestrator.Result, error)

	// ReviewWorkdir means what the Deps field of the same name means, for
	// this fleet: the working tree of the session keeping a card, for that
	// fleet's own review routes.
	ReviewWorkdir func(ctx context.Context, c board.Card) (string, error)
}

// forFleet is d with the capabilities of the fleet the request names in its
// fleet query parameter — the first fleet when it names none — in place of
// d's own. The fleet lives in the tab's address, as it does for the snapshot
// (see fleetView), so a card started, a document opened or an orchestrator
// pinned in one tab lands in that tab's fleet whatever another tab shows. A
// panel wired without Fleet has one fleet, d's own fields. A fleet no
// configuration has is answered 404 here, and false tells the handler to stop.
func (d Deps) forFleet(w http.ResponseWriter, r *http.Request) (Deps, bool) {
	if d.Fleet == nil {
		return d, true
	}
	f, err := d.Fleet(r.URL.Query().Get(fleetParam))
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return d, false
	}
	d.Team = f.Team
	d.TeamAgent = f.TeamAgent
	d.Transfer, d.Previous = f.Transfer, f.Previous
	d.BoardDir = f.BoardDir
	d.DocsRoots = f.DocsRoots
	d.CreateCard = f.CreateCard
	d.SetOrchestratorSession = f.SetOrchestratorSession
	d.OrchestratorPreview = f.OrchestratorPreview
	d.Appoint = f.Appoint
	d.StartWork = f.StartWork
	d.SendToSession = f.SendToSession
	d.CleanupSession = f.CleanupSession
	d.ReviewWorkdir = f.ReviewWorkdir
	return d, true
}
