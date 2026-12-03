package main

import (
	"net/http"

	"github.com/jrangelramos/agentic-dev-setup/cluster-update-dev-setup/cvocheck"
)

func (a *App) cvoClient() *cvocheck.Client {
	return &cvocheck.Client{Dyn: a.kube.Dyn, Token: a.kube.Config.BearerToken}
}

func (a *App) handleCVOCheck(w http.ResponseWriter, r *http.Request) {
	report, err := a.cvoClient().Check(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, report)
}

func (a *App) handleCVORestart(w http.ResponseWriter, r *http.Request) {
	a.startTask(w, "Restart CVO", a.cvoClient().Restart)
}
