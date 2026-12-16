package live

import (
	"fmt"
	"strings"
)

type Platform string

const (
	PlatformChzzk Platform = "chzzk"
	PlatformSoop  Platform = "soop"
)

func ParsePlatform(raw string) (Platform, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(PlatformChzzk):
		return PlatformChzzk, nil
	case string(PlatformSoop):
		return PlatformSoop, nil
	default:
		return "", fmt.Errorf("unknown platform %q", raw)
	}
}

func (p Platform) DisplayName() string {
	switch p {
	case PlatformChzzk:
		return "Chzzk"
	case PlatformSoop:
		return "Soop"
	default:
		return string(p)
	}
}

func (p Platform) Label() string {
	switch p {
	case PlatformChzzk:
		return "CHZZK"
	case PlatformSoop:
		return "SOOP"
	default:
		return strings.ToUpper(string(p))
	}
}

func (p Platform) Order() int {
	switch p {
	case PlatformChzzk:
		return 0
	case PlatformSoop:
		return 1
	default:
		return 2
	}
}
