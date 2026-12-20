package ember

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
)

var ErrNotSorted = errors.New("ember: sstable input not strictly sorted")

const sstableMagic = "EMBERSST"
const footerSize = 32

type EntryIterator interface {
	Valid() bool
	Next()
	Key() []byte
	Value() []byte
	Kind() Kind
}

type SSTableInfo struct {
	Entries     int
	Size        int64  // file size in bytes
	SmallestKey []byte // nil if there are no entries
	LargestKey  []byte // nil if there are no entries
}

type SSTableIndexEntry struct {
	offset int
	keyLen []byte
	key    []byte
}

type SSTableFooter struct {
	indexOffset uint64
	entryCount  uint64
	indexCRC    uint32
	footerCRC   uint32
	magic       []byte
}

func WriteSSTable(path string, it EntryIterator) (SSTableInfo, error) {
	ssTableFile := fmt.Sprintf("%s.tmp", path)
	ssTableFileHandle, err := os.OpenFile(ssTableFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return SSTableInfo{}, err
	}
	defer ssTableFileHandle.Close()
	writer := bufio.NewWriter(ssTableFileHandle)

	//write Records to File
	ssTableWriteInfo, err := writeSSTableData(writer, it)
	if err != nil {
		_ = removeFile(ssTableFile) // best effort; the write error is what matters
		return SSTableInfo{}, err
	}
	// sync file and directory

	err = ssTableFileHandle.Sync()
	if err != nil {
		_ = removeFile(ssTableFile)
		return SSTableInfo{}, err
	}

	err = os.Rename(ssTableFile, path)
	if err != nil {
		_ = removeFile(ssTableFile)
		return SSTableInfo{}, err
	}

	dirPath := filepath.Dir(path)
	dir, err := os.Open(dirPath)
	if err != nil {
		return SSTableInfo{}, err
	}
	defer dir.Close()
	err = dir.Sync()
	if err != nil {
		return SSTableInfo{}, err
	}

	return ssTableWriteInfo, nil
}

func writeSSTableData(writer *bufio.Writer, it EntryIterator) (SSTableInfo, error) {
	reusableBuffer := make([]byte, 0, 1024)
	entryCount := 0
	var currentKey []byte
	var smallestKey, largestKey []byte
	var indexEntries []SSTableIndexEntry
	currentOffSet := 0
	hasPreviousKey := false
	for ; it.Valid(); it.Next() {
		if hasPreviousKey && bytes.Compare(currentKey, it.Key()) >= 0 {
			return SSTableInfo{}, ErrNotSorted
		}
		hasPreviousKey = true
		record := Record{
			Key:   clone(it.Key()),
			Value: clone(it.Value()),
			Kind:  it.Kind(),
		}
		reusableBuffer = binary.AppendUvarint(reusableBuffer[:0], uint64(len(it.Key())))
		indexEntries = append(indexEntries, SSTableIndexEntry{
			offset: currentOffSet,
			keyLen: clone(reusableBuffer),
			key:    clone(it.Key()),
		})
		reusableBuffer = AppendRecord(reusableBuffer[:0], record)
		writer.Write(reusableBuffer)
		if entryCount <= 0 {
			smallestKey = clone(it.Key())
		}
		entryCount++
		currentKey = clone(it.Key())
		currentOffSet += len(reusableBuffer)
	}
	largestKey = currentKey
	indexByteSize, err := writeIndexToSSTable(writer, indexEntries)
	if err != nil {
		return SSTableInfo{}, err
	}

	// index CRC
	err = writeSSTableFooter(writer, uint64(currentOffSet), uint64(entryCount), indexEntries)
	if err != nil {
		return SSTableInfo{}, err
	}
	err = writer.Flush()
	if err != nil {
		return SSTableInfo{}, err
	}

	return SSTableInfo{
		Entries:     entryCount,
		Size:        int64(currentOffSet + indexByteSize + footerSize),
		SmallestKey: smallestKey,
		LargestKey:  largestKey,
	}, nil
}

func writeIndexToSSTable(writer *bufio.Writer, indexEntries []SSTableIndexEntry) (int, error) {
	indexTotalBytes := 0
	for entry := range indexEntries {
		var indexEntry []byte
		indexEntry = append(indexEntry, indexEntries[entry].keyLen...)
		indexEntry = append(indexEntry, indexEntries[entry].key...)
		indexEntry = binary.AppendUvarint(indexEntry, uint64(indexEntries[entry].offset))
		indexTotalBytes += len(indexEntry)
		_, err := writer.Write(indexEntry)
		if err != nil {
			return 0, err
		}
	}

	return indexTotalBytes, nil
}

func writeSSTableFooter(writer *bufio.Writer, indexOffset uint64, entryCount uint64, indexEntries []SSTableIndexEntry) error {
	offSetBinary := binary.LittleEndian.AppendUint64([]byte{}, indexOffset)
	_, err := writer.Write(offSetBinary)
	if err != nil {
		return err
	}

	entryCountBinary := binary.LittleEndian.AppendUint64([]byte{}, entryCount)
	_, err = writer.Write(entryCountBinary)
	if err != nil {
		return err
	}

	indexData := make([]byte, 0)
	for _, entry := range indexEntries {
		indexData = append(indexData, entry.keyLen...)
		indexData = append(indexData, entry.key...)
		indexData = binary.AppendUvarint(indexData, uint64(entry.offset))
	}

	table := crc32.MakeTable(crc32.Castagnoli)
	indexChecksumBytes := binary.LittleEndian.AppendUint32([]byte{}, crc32.Checksum(indexData, table))
	_, err = writer.Write(indexChecksumBytes)
	if err != nil {
		return err
	}
	footerBytes := make([]byte, 0, 20)
	footerBytes = append(footerBytes, offSetBinary...)
	footerBytes = append(footerBytes, entryCountBinary...)
	footerBytes = append(footerBytes, indexChecksumBytes...)

	footerChecksumBytes := binary.LittleEndian.AppendUint32([]byte{}, crc32.Checksum(footerBytes, table))

	_, err = writer.Write(footerChecksumBytes)
	if err != nil {
		return err
	}

	_, err = writer.Write([]byte(sstableMagic))
	if err != nil {
		return err
	}

	return nil
}

func removeFile(filePath string) error {
	return os.Remove(filePath)
}
