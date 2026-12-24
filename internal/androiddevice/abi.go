package androiddevice

import "fmt"

// ABI is an Android ABI directory name under jniLibs.
type ABI string

const (
	Arm64  ABI = "arm64-v8a"
	Armv7  ABI = "armeabi-v7a"
	X86_64 ABI = "x86_64"
	X86    ABI = "x86"
)

// String returns the name Gradle uses for the ABI directory.
func (a ABI) String() string { return string(a) }

// ParseABI accepts the four ABIs upstream builds and names in errors the same
// way, so a device's ro.product.cpu.abi can be used as a path component only
// after it has been checked here.
func ParseABI(name string) (ABI, error) {
	switch name {
	case string(Arm64):
		return Arm64, nil
	case string(Armv7):
		return Armv7, nil
	case string(X86_64):
		return X86_64, nil
	case string(X86):
		return X86, nil
	default:
		return "", fmt.Errorf("unknown Android ABI `%s`; use one of arm64-v8a, armeabi-v7a, x86_64, x86", name)
	}
}
