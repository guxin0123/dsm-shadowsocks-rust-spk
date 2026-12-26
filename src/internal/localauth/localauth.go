// Package localauth checks local DSM account membership without privileged tools.
package localauth

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	administratorsGroup = "administrators"
	maxDatabaseSize     = 1 << 20
)

var validLocalUserName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// IsAdministrator reports whether user is a local account whose primary group
// or supplementary groups include the local "administrators" group. Domain
// accounts and unknown names fail closed because they are absent from the
// local passwd database.
func IsAdministrator(user, passwdPath, groupPath string) (bool, error) {
	if !validLocalUserName.MatchString(user) {
		return false, nil
	}
	passwdData, err := readDatabase(passwdPath)
	if err != nil {
		return false, fmt.Errorf("read passwd database: %w", err)
	}
	groupData, err := readDatabase(groupPath)
	if err != nil {
		return false, fmt.Errorf("read group database: %w", err)
	}

	var userGID string
	foundUser := false
	for _, line := range strings.Split(string(passwdData), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), ":")
		if len(fields) >= 4 && fields[0] == user {
			userGID = fields[3]
			foundUser = true
			break
		}
	}
	if !foundUser {
		return false, nil
	}
	if _, err := strconv.ParseUint(userGID, 10, 32); err != nil {
		return false, errors.New("invalid primary group id in passwd database")
	}

	foundGroup := false
	for _, line := range strings.Split(string(groupData), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), ":")
		if len(fields) < 4 || fields[0] != administratorsGroup {
			continue
		}
		foundGroup = true
		if _, err := strconv.ParseUint(fields[2], 10, 32); err != nil {
			return false, errors.New("invalid group id in group database")
		}
		if fields[2] == userGID {
			return true, nil
		}
		for _, member := range strings.Split(fields[3], ",") {
			if member == user {
				return true, nil
			}
		}
		break
	}
	if !foundGroup {
		return false, errors.New("administrators group is missing from group database")
	}
	return false, nil
}

func readDatabase(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxDatabaseSize {
		return nil, errors.New("database file is unexpectedly large")
	}
	return os.ReadFile(path)
}
