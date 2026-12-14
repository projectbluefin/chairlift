package firstrun

import (
	"path"
	"strings"

	"github.com/projectbluefin/chairlift/internal/imageinfo"
)

// ImageBrand names the image's embedded wordmarks and their accessible label.
// This display choice grants no support for privileged image operations.
type ImageBrand struct {
	Name       string
	LightAsset string
	DarkAsset  string
}

// BrandForImage selects branding from the descriptor's image name, or the
// reference's repository name when the descriptor omits it. Hyphenated variants
// share their family's artwork; Bluefin Classic (ublue-os/bluefin on
// non-LTS streams) and Bluefin LTS (bluefin-lts or bluefin on lts* streams)
// carry their own wordmarks, while Dakota and unknown images retain the
// flagship Bluefin wordmark.
func BrandForImage(info imageinfo.Info) ImageBrand {
	name := info.Name
	if name == "" {
		name = path.Base(info.CleanRef())
		name, _, _ = strings.Cut(name, "@")
	}
	name = strings.ToLower(name)
	tag := strings.ToLower(info.EffectiveTag())
	isBluefinFamily := (name == "bluefin" || strings.HasPrefix(name, "bluefin-")) &&
		!strings.HasPrefix(name, "bluefin-server")
	isBluefinLTS := name == "bluefin-lts" || strings.HasPrefix(name, "bluefin-lts-") ||
		(isBluefinFamily && (tag == "lts" || strings.HasPrefix(tag, "lts-")))
	switch {
	case name == "bazzite" || strings.HasPrefix(name, "bazzite-"):
		return ImageBrand{
			Name:       "Bazzite",
			LightAsset: "assets/bazzite-wordmark-light.svg",
			DarkAsset:  "assets/bazzite-wordmark-dark.svg",
		}
	case name == "aurora" || strings.HasPrefix(name, "aurora-"):
		return ImageBrand{
			Name:       "Aurora",
			LightAsset: "assets/aurora-wordmark.svg",
			DarkAsset:  "assets/aurora-wordmark.svg",
		}
	case isBluefinLTS:
		return ImageBrand{
			Name:       "Bluefin LTS",
			LightAsset: "assets/bluefin-lts-wordmark-light.svg",
			DarkAsset:  "assets/bluefin-lts-wordmark-dark.svg",
		}
	case isBluefinFamily:
		return ImageBrand{
			Name:       "Bluefin Classic",
			LightAsset: "assets/bluefin-classic-wordmark-light.svg",
			DarkAsset:  "assets/bluefin-classic-wordmark-dark.svg",
		}
	default:
		return ImageBrand{
			Name:       "Bluefin",
			LightAsset: AssetWordmarkLight,
			DarkAsset:  AssetWordmarkDark,
		}
	}
}
