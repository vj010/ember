package ember

import (
	"os"
)

type RecoveryResult struct {
	Records        []Record
	ValidBytes     int64
	DiscardedBytes int64
	Reason         error
}

func ReplayLog(path string) (RecoveryResult, error) {
	result := RecoveryResult{
		Records:        []Record{},
		ValidBytes:     0,
		DiscardedBytes: 0,
		Reason:         nil,
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		return RecoveryResult{}, nil
	}

	bytes, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}

	var currentOffset int64
	var records []Record
	var i int64
	for i = 0; currentOffset < int64(len(bytes)); {
		record, byteCount, err := DecodeRecord(bytes[currentOffset:])
		if err != nil {
			result.DiscardedBytes = int64(len(bytes)) - currentOffset
			result.Reason = err
			break
		}
		currentOffset += int64(byteCount)
		records = append(records, record)
		result.Records = records
		result.ValidBytes += int64(byteCount)
		i += int64(byteCount)
	}

	// Implementation for replaying the log and populating the result

	return result, nil
}

func RecoverLog(path string) (RecoveryResult, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return RecoveryResult{}, nil
	}
	recoveryResult, err := ReplayLog(path)
	if err != nil {
		return RecoveryResult{}, err
	}
	if recoveryResult.DiscardedBytes > 0 {
		err = os.Truncate(path, recoveryResult.ValidBytes)
		if err != nil {
			return recoveryResult, err
		}
		file, err := os.OpenFile(path, os.O_RDWR, 0644)
		if err != nil {
			return recoveryResult, err
		}
		defer file.Close()
		err = file.Sync()
		if err != nil {
			return recoveryResult, err
		}
	}

	return recoveryResult, nil
}
