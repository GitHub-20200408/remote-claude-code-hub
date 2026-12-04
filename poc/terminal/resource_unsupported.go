//go:build !linux

package terminal

func ReadResourceUsage(_ []int) (ResourceUsage, error) {
	return ResourceUsage{}, ErrUnsupported
}
