package config

func ValidArtQuality(q string) bool {
	switch q {
	case "", "original", "hd", "standard", "compact":
		return true
	}
	return false
}

// Zero requests the provider's original image, including for legacy profiles.
func ArtworkWidths(q string) (poster, background int) {
	switch q {
	case "compact":
		return 342, 780
	case "standard":
		return 500, 1280
	case "hd":
		return 780, 1280
	default:
		return 0, 0
	}
}
