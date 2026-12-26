package picture

import (
	"context"
	"errors"
)

// Page needs pipes to the browser that Go cannot pass on here.
func Page(context.Context, string, string, string) ([]byte, error) {
	return nil, errors.New("pictures of pages do not work on Windows yet")
}
