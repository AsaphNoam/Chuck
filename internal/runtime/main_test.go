package runtime

import (
	"fmt"
	"os"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/testfixture"
)

var fakeACP testfixture.FakeACP

func TestMain(m *testing.M) {
	if err := os.Unsetenv(providerexec.RuntimeRootEnv); err != nil {
		panic(err)
	}
	code := m.Run()
	if err := fakeACP.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

func buildFakeACP(t *testing.T) string {
	t.Helper()
	return fakeACP.Copy(t)
}
