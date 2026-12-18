package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	config "sidravia/internal/connection/configstore"
	"sidravia/internal/document/securefile"
	"sidravia/internal/ipc/contract"
)

// configurationPage uses the ordered catalog snapshot and its opaque edit
// versions. A changed catalog invalidates the cursor rather than returning a
// mixed generation. No per-client snapshot or cursor is retained by the daemon.
func configurationPage(values []contract.ConfigurationResult, protection securefile.ProtectionStatus, cursor string) (json.RawMessage, error) {
	var snapshot string
	start := 0
	if cursor != "" {
		version, offset, ok := strings.Cut(cursor, ":")
		index, err := strconv.Atoi(offset)
		if !ok || err != nil || index <= 0 {
			return nil, NewResolutionFailure(InvalidConfiguration, nil)
		}
		snapshot = configurationSnapshotDigest(values, protection)
		if version != snapshot || index >= len(values) {
			return nil, config.ErrVersionConflict
		}
		start = index
	}
	// Leave room for the result and response envelopes. A single oversized
	// legacy row still gets its own bounded configuration response.
	const pageBudget = 48 * 1024
	end := len(values)
	if end-start > 1 {
		end = start
		size := 0
		var rowSize configurationRowSize
		encoder := json.NewEncoder(&rowSize)
		for end < len(values) {
			rowSize = 0
			if err := encoder.Encode(values[end]); err != nil {
				return nil, err
			}
			// Encode writes a trailing newline, which accounts for the separator.
			if end > start && size+int(rowSize) > pageBudget {
				break
			}
			size += int(rowSize)
			end++
			if size >= pageBudget {
				break
			}
		}
	}
	result := contract.ConfigurationListResult{
		StorageProtection: string(protection), Configurations: values[start:end],
	}
	if end < len(values) {
		if snapshot == "" {
			snapshot = configurationSnapshotDigest(values, protection)
		}
		result.NextCursor = snapshot + ":" + strconv.Itoa(end)
	}
	return contract.MarshalConfigurationListResult(result)
}

func configurationSnapshotDigest(values []contract.ConfigurationResult, protection securefile.ProtectionStatus) string {
	digest := sha256.New()
	line := append([]byte(protection), '\n')
	digest.Write(line)
	for _, value := range values {
		line = append(line[:0], value.ConfigurationID...)
		line = append(line, ' ')
		line = append(line, value.Version...)
		line = append(line, '\n')
		digest.Write(line)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

type configurationRowSize int

func (size *configurationRowSize) Write(row []byte) (int, error) {
	*size += configurationRowSize(len(row))
	return len(row), nil
}
