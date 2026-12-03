package server

import (
	"net/http"

	"github.com/kroticw/fleetdeck/internal/domains"
)

// The routes that make and change the operator's domains (internal/domains),
// and the one that offers the repositories inside a directory to put in one.
// Every write is answered 204 and refreshes the panel, whose snapshot carries
// the domains; a refusal is 422 in the store's own words.

func (d Deps) domainStore(w http.ResponseWriter) *domains.Store {
	if d.Domains == nil {
		unavailable(w, "a domains store")
	}
	return d.Domains
}

// domainWrite answers a store change.
func (d Deps) domainWrite(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	d.changed()
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) handleCreateDomain(w http.ResponseWriter, r *http.Request) {
	store := d.domainStore(w)
	if store == nil {
		return
	}
	var body domains.Domain
	if !decodeBody(w, r, &body) {
		return
	}
	d.domainWrite(w, store.Create(body))
}

func (d Deps) handleRenameDomain(w http.ResponseWriter, r *http.Request) {
	store := d.domainStore(w)
	if store == nil {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	d.domainWrite(w, store.Rename(r.PathValue("name"), body.Name))
}

func (d Deps) handleDeleteDomain(w http.ResponseWriter, r *http.Request) {
	if store := d.domainStore(w); store != nil {
		d.domainWrite(w, store.Delete(r.PathValue("name")))
	}
}

func (d Deps) handleAddDomainRepo(w http.ResponseWriter, r *http.Request) {
	store := d.domainStore(w)
	if store == nil {
		return
	}
	var body struct {
		Repo string `json:"repo"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	d.domainWrite(w, store.AddRepo(r.PathValue("name"), body.Repo))
}

func (d Deps) handleRemoveDomainRepo(w http.ResponseWriter, r *http.Request) {
	if store := d.domainStore(w); store != nil {
		d.domainWrite(w, store.RemoveRepo(r.PathValue("name"), r.URL.Query().Get("repo")))
	}
}

func (d Deps) handleRepos(w http.ResponseWriter, r *http.Request) {
	store := d.domainStore(w)
	if store == nil {
		return
	}
	repos, err := store.ReposIn(r.URL.Query().Get("dir"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"repos": repos})
}
