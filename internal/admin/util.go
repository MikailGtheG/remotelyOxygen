package admin

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var (
	reServiceName = regexp.MustCompile(`^[A-Za-z0-9_.@:\-]{1,256}$`)
	reTaskPath    = regexp.MustCompile(`^[\\/A-Za-z0-9 _.@:\-(){}\[\]]{1,400}$`)
	reEnvName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_()]{0,127}$`)
	reUserName    = regexp.MustCompile(`^[A-Za-z0-9 ._\-$]{1,104}$`)
)

// run startet ein Programm mit festen Argumenten, Zeitlimit und begrenzter Ausgabe.
func run(timeout time.Duration, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	hide(cmd)
	if env != nil {
		cmd.Env = env
	}
	var out, errb limitedBuffer
	out.max, errb.max = 32<<20, 64<<10
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("%s: Zeitüberschreitung", name)
	}
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if len(msg) > 400 {
			msg = msg[:400]
		}
		if msg != "" {
			return out.Bytes(), errors.New(msg)
		}
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil // Rest verwerfen, Prozess nicht blockieren
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
