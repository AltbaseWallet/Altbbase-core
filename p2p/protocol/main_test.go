package protocol

import (
	"os"
	"testing"

	"altbase.io/go-altbase/log"
	"github.com/sirupsen/logrus"
)

func TestMain(m *testing.M) {
	// Comment / un comment below to see log output while testing
	// log.ConfigureLogger(log.WithNullLogger())
	log.Global.SetLevel(logrus.DebugLevel)
	os.Exit(m.Run())
}
