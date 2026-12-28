package policy

import (
	"fmt"

	"github.com/jpease/emu/internal/imageext"
)

// resolveImage checks the repo-only image key: the name of an image extension under the config directory's images/,
// whose image emu build builds and the repo's container sessions run (#75, #87, #95).
func resolveImage(v *string, check func(key string, err error)) imageext.Name {
	if v == nil {
		return ""
	}
	n, err := imageext.ParseName(*v)
	if err == nil && n.IsApt() {
		err = fmt.Errorf("%s is a name emu gives the image of an apt list; set apt", n)
	}
	check("image", err)
	return n
}

// RepoImage is root's image extension; "" is the base image. root is the repo's resolved root.
func (p *Policy) RepoImage(root string) imageext.Name { return p.table(root).image }

// ImageSetting is the image a repo's sessions run, as `emu policy show` prints it: n's image (from the repo's table)
// or base. container is false on the macOS routes, which run no image.
func ImageSetting(n imageext.Name, base string, container bool) Effective {
	switch {
	case n == "":
		return Effective{"image", base, FromDefault}
	case !container:
		return Effective{"image", n.Tag() + " (container route only; unused here)", FromRepo}
	}
	return Effective{"image", n.Tag(), FromRepo}
}
