package utils

import (
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/viper"

	"altbase.io/go-altbase/altbase"
	"altbase.io/go-altbase/altbase/altbaseconfig"
	"altbase.io/go-altbase/altbasestats"
	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/internal/altbaseapi"
	"altbase.io/go-altbase/log"
	"altbase.io/go-altbase/metrics_config"
	"altbase.io/go-altbase/node"
	"altbase.io/go-altbase/params"
	"github.com/syndtr/goleveldb/leveldb"
)

func OpenBackendDB() (*leveldb.DB, error) {
	dataDir := viper.GetString(DataDirFlag.Name)
	if _, err := os.Stat(dataDir); os.IsNotExist(err) {
		err := os.MkdirAll(dataDir, 0755)
		if err != nil {
			log.Global.Errorf("error creating data directory: %s", err)
			return nil, err
		}
	}
	dbPath := path.Join(dataDir, "altbasebackend")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		// Keep the coordinator state in databases created before the rename.
		legacyPath := path.Join(dataDir, "quaibackend")
		if _, legacyErr := os.Stat(legacyPath); legacyErr == nil {
			dbPath = legacyPath
		} else if !os.IsNotExist(legacyErr) {
			return nil, legacyErr
		}
	}
	return leveldb.OpenFile(dbPath, nil)
}

// GetRunningZones returns the slices that are processing state (which are only zones)
func GetRunningZones() []common.Location {
	slices := strings.Split(viper.GetString(SlicesRunningFlag.Name), ",")

	// Sanity checks
	if slices[0] == "" {
		Fatalf("no slices are specified")
	}
	runningSlices := []common.Location{}
	for _, slice := range slices {
		location := common.Location{slice[1] - 48, slice[3] - 48}
		if location.Region() > common.MaxRegions || location.Zone() > common.MaxZones {
			Fatalf("invalid slice: %s", location)
		}
		runningSlices = append(runningSlices, location)
	}
	return runningSlices
}

// getRegionsRunning returns the regions running
func GetRunningRegions(runningSlices []common.Location) []byte {
	runningRegions := []byte{}
	for _, slice := range runningSlices {
		if !slices.Contains(runningRegions, slice[0]) {
			runningRegions = append(runningRegions, slice[0])
		}
	}
	return runningRegions
}

func StartNode(stack *node.Node) {
	if err := stack.Start(); err != nil {
		Fatalf("Error starting protocol stack: %v", err)
	}
	// TODO: Stop the node if the memory pressure
}

// makeConfigNode loads altbase configuration and creates a blank node instance.
func makeConfigNode(slicesRunning []common.Location, nodeLocation common.Location, currentExpansionNumber uint8, logger *log.Logger) (*node.Node, altbaseconfig.AltbaseConfig) {
	// Load defaults.
	cfg := altbaseconfig.AltbaseConfig{
		Altbase: altbaseconfig.Defaults,
		Node:    defaultNodeConfig(),
		Metrics: metrics_config.DefaultConfig,
	}

	// Apply flags.
	// set the node location
	logger.WithField("location", nodeLocation).Info("Node Location")
	cfg.Node.NodeLocation = nodeLocation

	SetNodeConfig(&cfg.Node, nodeLocation, logger)
	stack, err := node.New(&cfg.Node, logger)
	if err != nil {
		Fatalf("Failed to create the protocol stack: %v", err)
	}
	SetAltbaseConfig(stack, &cfg.Altbase, slicesRunning, nodeLocation, currentExpansionNumber, logger)

	cfg.Altbasestats.URL = viper.GetString(AltbaseStatsURLFlag.Name)

	return stack, cfg
}

func defaultNodeConfig() node.Config {
	cfg := node.DefaultConfig
	cfg.Name = ""
	cfg.Version = params.VersionWithCommit("", "")
	cfg.HTTPModules = append(cfg.HTTPModules, "altbase", "net")
	cfg.WSModules = append(cfg.WSModules, "altbase")
	return cfg
}

// makeFullNode loads altbase configuration and creates the Altbase backend.
func makeFullNode(p2p altbase.NetworkingAPI, nodeLocation common.Location, slicesRunning []common.Location, currentExpansionNumber uint8, genesisBlock *types.WorkObject, logger *log.Logger) (*node.Node, altbaseapi.Backend) {
	stack, cfg := makeConfigNode(slicesRunning, nodeLocation, currentExpansionNumber, logger)
	startingExpansionNumber := viper.GetUint64(StartingExpansionNumberFlag.Name)
	backend, err := RegisterAltbaseService(stack, p2p, cfg.Altbase, cfg.Node.NodeLocation.Context(), currentExpansionNumber, startingExpansionNumber, genesisBlock, logger)
	if err != nil {
		log.Global.WithField("err", err).Error("Unable to create full node")
		return nil, nil
	}
	sendfullstats := viper.GetBool(SendFullStatsFlag.Name)
	// Add the Altbase Stats daemon if requested.
	if cfg.Altbasestats.URL != "" && backend.ProcessingState() {
		RegisterAltbaseStatsService(stack, backend, cfg.Altbasestats.URL, sendfullstats)
	}
	return stack, backend
}

// RegisterAltbaseService adds a Altbase client to the stack.
// The second return value is the full node instance, which may be nil if the
// node is running as a light client.
func RegisterAltbaseService(stack *node.Node, p2p altbase.NetworkingAPI, cfg altbaseconfig.Config, nodeCtx int, currentExpansionNumber uint8, startingExpansionNumber uint64, genesisBlock *types.WorkObject, logger *log.Logger) (altbaseapi.Backend, error) {
	backend, err := altbase.New(stack, p2p, &cfg, nodeCtx, currentExpansionNumber, startingExpansionNumber, genesisBlock, logger, viper.GetInt(WSMaxSubsFlag.Name))
	if err != nil {
		Fatalf("Failed to register the Altbase service: %v", err)
	}
	return backend.APIBackend, nil
}

// RegisterAltbaseStatsService configures the Altbase Stats daemon and adds it to
// the given node.
func RegisterAltbaseStatsService(stack *node.Node, backend altbaseapi.Backend, url string, sendfullstats bool) {
	if err := altbasestats.New(stack, backend, url, sendfullstats); err != nil {
		Fatalf("Failed to register the Altbase Stats service: %v", err)
	}
}

// Fatalf formats a message to standard error and exits the program.
// The message is also printed to standard output if standard error
// is redirected to a different file.
func Fatalf(format string, args ...interface{}) {
	w := io.MultiWriter(os.Stdout, os.Stderr)
	if runtime.GOOS == "windows" {
		// The SameFile check below doesn't work on Windows.
		// stdout is unlikely to get redirected though, so just print there.
		w = os.Stdout
	} else {
		outf, _ := os.Stdout.Stat()
		errf, _ := os.Stderr.Stat()
		if outf != nil && errf != nil && os.SameFile(outf, errf) {
			w = os.Stderr
		}
	}
	fmt.Fprintf(w, "Fatal: "+format+"\n", args...)
	os.Exit(1)
}
