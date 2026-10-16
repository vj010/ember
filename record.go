package ember

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
)

type Kind byte

const (
	KindPut    Kind = 1
	KindDelete Kind = 2
)

type Record struct {
	Kind  Kind
	Key   []byte
	Value []byte
}

var (
	ErrCorrupt     = errors.New("ember: corrupt record")
	ErrShortBuffer = errors.New("ember: incomplete record")
)

var crc32Table = crc32.MakeTable(crc32.Castagnoli)

func AppendRecord(dst []byte, record Record) []byte {
	keyLen := uint64(len(record.Key))
	valueLen := uint64(len(record.Value))
	allBytes := binary.AppendUvarint([]byte{}, keyLen)
	allBytes = binary.AppendUvarint(allBytes, valueLen)
	allBytes = append(append(append(allBytes, byte(record.Kind)), record.Key...), record.Value...)
	sum := crc32.Checksum(allBytes, crc32Table)

	dst = append(dst, binary.LittleEndian.AppendUint32([]byte{}, sum)...)
	dst = append(dst, allBytes...)
	return dst
}

func DecodeRecord(src []byte) (Record, int, error) {
	if len(src) <= 4 {
		return Record{}, 0, ErrShortBuffer
	}
	crcValue := binary.LittleEndian.Uint32(src[:4])

	keyLen, n := binary.Uvarint(src[4:])
	if n < 0 {
		return Record{}, 0, ErrCorrupt
	}
	if n == 0 {
		return Record{}, 0, ErrShortBuffer
	}
	remaining := len(src) - 4 - n
	if remaining < 0 {
		return Record{}, 0, ErrShortBuffer
	}

	valueLen, m := binary.Uvarint(src[4+n:])
	if m < 0 {
		return Record{}, 0, ErrCorrupt
	}
	if m == 0 {
		return Record{}, 0, ErrShortBuffer
	}

	remaining -= m

	if remaining < 0 {
		return Record{}, 0, ErrShortBuffer
	}

	metaDataLen := 4 + n + m
	remaining -= 1
	if remaining < 0 {
		return Record{}, 0, ErrShortBuffer
	}
	kind := Kind(src[metaDataLen])

	if kind != KindPut && kind != KindDelete {
		return Record{}, 0, ErrCorrupt
	}

	keyOff := metaDataLen + 1

	if uint64(remaining) < keyLen {
		return Record{}, 0, ErrShortBuffer
	}
	key := make([]byte, keyLen)
	copy(key, src[keyOff:uint64(keyOff)+keyLen])

	valueOff := keyOff + int(keyLen)
	remaining -= int(keyLen)
	if uint64(remaining) < valueLen {
		return Record{}, 0, ErrShortBuffer
	}
	value := make([]byte, valueLen)
	copy(value, src[valueOff:uint64(valueOff)+valueLen])

	sum := crc32.Checksum(src[4:valueOff+int(valueLen)], crc32Table)
	if crcValue != sum {
		return Record{}, 0, ErrCorrupt
	}

	return Record{Kind: kind, Key: key, Value: value}, valueOff + int(valueLen), nil
}
