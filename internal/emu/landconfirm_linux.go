package emu

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// platformConfirmer refuses every landing: there is no confirmation window on Linux, and D-149 allows no terminal
// prompt, flag or variable in its place.
func platformConfirmer(*config.Config) importer.Confirmer { return refusingConfirmer{} }

type refusingConfirmer struct{}

func (refusingConfirmer) ConfirmLanding(importer.Confirmation) (importer.Confirmed, error) {
	return importer.Confirmed{}, sys.RefuseNoTry("emu land needs emu-confirm, the macOS confirmation window, and this host runs linux; nothing landed")
}
