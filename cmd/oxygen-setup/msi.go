package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// Keine freien Setup-Flags aus MSI-Eingabefeldern übernehmen.
func configureMSI(root string, args []string) error {
	if !filepath.IsAbs(root) || len(args) != 3 {
		return errors.New("MSI-Eingaben unvollständig")
	}
	port, err := strconv.Atoi(args[0])
	if err != nil {
		return errors.New("ungültiger Port")
	}
	days, err := strconv.Atoi(args[1])
	if err != nil {
		return errors.New("ungültige Aufbewahrungsdauer")
	}
	dir := filepath.Join(root, "remotelyOxygen-MSI", "Data")
	_, err = os.Stat(filepath.Join(dir, "config.json"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return configure(options{dir: dir, port: port, network: args[2], days: days, keep: err == nil})
}
