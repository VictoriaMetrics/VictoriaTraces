package apptest

import (
	"fmt"
	"regexp"
)

// Vtselect holds the state of a VictoriaTraces app, which runs with -storageNode
// and serves queries from remote storage nodes instead of the local storage.
type Vtselect struct {
	*app

	httpListenAddr string
}

// StartVtselect starts an instance of VictoriaTraces with the given -storageNode
// addresses, flags and extra environment variables.
func StartVtselect(instance string, storageNodes, flags, env []string) (*Vtselect, error) {
	for _, sn := range storageNodes {
		flags = append(flags, "-storageNode="+sn)
	}
	app, stderrExtracts, err := startApp(instance, "../../bin/victoria-traces-race", flags, &appOptions{
		env: env,
		defaultFlags: map[string]string{
			"-httpListenAddr":     "127.0.0.1:0",
			"-otlpGRPCListenAddr": "127.0.0.1:0",
			"-otlpGRPC.tls":       "false",
		},
		extractREs: []*regexp.Regexp{
			httpListenAddrRE,
		},
	})
	if err != nil {
		return nil, err
	}

	return &Vtselect{
		app:            app,
		httpListenAddr: stderrExtracts[0],
	}, nil
}

// HTTPAddr returns the address at which the vtselect process is listening for http connections.
func (app *Vtselect) HTTPAddr() string {
	return app.httpListenAddr
}

// String returns the string representation of the vtselect app state.
func (app *Vtselect) String() string {
	return fmt.Sprintf("{app: %s httpListenAddr: %q}", app.app, app.httpListenAddr)
}
