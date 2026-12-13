package server_test

import (
	"os"
	"testing"

	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func TestMain(m *testing.M) {
	os.Exit(storetest.Main(m.Run))
}
