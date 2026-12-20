package doku

import "fmt"

// tlv encodes one EMV tag: id, two-digit length, value. Values longer than 99
// are cut, because the length field holds two digits.
func tlv(id, value string) string {
	if len(value) > 99 {
		value = value[:99]
	}
	return fmt.Sprintf("%s%02d%s", id, len(value), value)
}

// crc16 is CRC-16/CCITT-FALSE, the checksum EMV QR codes end with.
func crc16(data string) uint16 {
	crc := uint16(0xFFFF)
	for i := 0; i < len(data); i++ {
		crc ^= uint16(data[i]) << 8
		for b := 0; b < 8; b++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// buildQRContent returns a well-formed dynamic EMV QR. The acquirer id is
// ID.DOKU.MOCK, which no real wallet can route, so it can never take money.
func buildQRContent(referenceNo, terminalID, postalCode, amountValue string) string {
	s := tlv("00", "01") + // payload format
		tlv("01", "12") + // dynamic QR
		tlv("26", tlv("00", "ID.DOKU.MOCK")+tlv("01", referenceNo)) +
		tlv("52", "5999") + // merchant category
		tlv("53", "360") + // IDR
		tlv("54", amountValue) +
		tlv("58", "ID") +
		tlv("59", "MOCK DOKU MERCHANT") +
		tlv("60", "JAKARTA") +
		tlv("61", postalCode) +
		tlv("62", tlv("07", terminalID)) +
		"6304"
	return s + fmt.Sprintf("%04X", crc16(s))
}
