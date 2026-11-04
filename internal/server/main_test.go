package server_test

import (
	"os"
	"testing"

	"github.com/ksoichiro/fuda/internal/store/storetest"
)

func TestMain(m *testing.M) {
	os.Exit(storetest.Main(m.Run))
}
