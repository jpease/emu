package emu

import (
	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/sys"
)

// platformConfirmer refuses every landing: there is no confirmation window on Linux, and D-149 allows no terminal
// prompt, flag or variable in its place. The refusal names the merge the owner can run instead.
func platformConfirmer(*config.Config) importer.Confirmer { return refusingConfirmer{} }

type refusingConfirmer struct{}

func (refusingConfirmer) ConfirmLanding(c importer.Confirmation) (importer.Confirmed, error) {
	const why = "emu land needs emu-confirm, the macOS confirmation window, and this host runs linux; nothing landed"
	if c.Target == importer.TargetPush { // a local merge is not what was asked
		return importer.Confirmed{}, sys.RefuseNoTry(why)
	}
	merge, err := importer.MergeByHand(c)
	if err != nil {
		return importer.Confirmed{}, err
	}
	return importer.Confirmed{}, sys.Refuse(why+"\n  read the diff, then merge it yourself with hooks off", merge)
}
