package crypto

// rollLeft rotates in left by count%8 bits.
// Ported from net/encryption/MapleCustomEncryption.java:rollLeft.
func rollLeft(in byte, count int) byte {
	tmp := uint(in)
	tmp <<= uint(count % 8)
	return byte((tmp & 0xFF) | (tmp >> 8))
}

// rollRight rotates in right by count%8 bits.
// Ported from net/encryption/MapleCustomEncryption.java:rollRight.
func rollRight(in byte, count int) byte {
	tmp := uint(in)
	tmp = (tmp << 8) >> uint(count%8)
	return byte((tmp & 0xFF) | (tmp >> 8))
}

// ShandaEncrypt applies the 6-round MapleStory custom (Shanda) encryption
// to data in place and returns data.
//
// In the Voyage/Netty pipeline (net/encryption/PacketEncoder.java:encode),
// ShandaEncrypt is applied to the packet payload BEFORE MapleAESOFB.Crypt.
//
// Ported from net/encryption/MapleCustomEncryption.java:encryptData.
func ShandaEncrypt(data []byte) []byte {
	for j := 0; j < 6; j++ {
		var remember byte
		dataLength := byte(len(data))
		if j%2 == 0 {
			for i := 0; i < len(data); i++ {
				cur := data[i]
				cur = rollLeft(cur, 3)
				cur += dataLength
				cur ^= remember
				remember = cur
				cur = rollRight(cur, int(dataLength))
				cur = ^cur
				cur += 0x48
				dataLength--
				data[i] = cur
			}
		} else {
			for i := len(data) - 1; i >= 0; i-- {
				cur := data[i]
				cur = rollLeft(cur, 4)
				cur += dataLength
				cur ^= remember
				remember = cur
				cur ^= 0x13
				cur = rollRight(cur, 3)
				dataLength--
				data[i] = cur
			}
		}
	}
	return data
}

// ShandaDecrypt reverses the 6-round MapleStory custom (Shanda) encryption
// on data in place and returns data.
//
// In the Voyage/Netty pipeline (net/encryption/PacketDecoder.java:decode),
// ShandaDecrypt is applied to the packet payload AFTER MapleAESOFB.Crypt.
//
// Ported from net/encryption/MapleCustomEncryption.java:decryptData.
func ShandaDecrypt(data []byte) []byte {
	for j := 1; j <= 6; j++ {
		var remember byte
		dataLength := byte(len(data))
		if j%2 == 0 {
			for i := 0; i < len(data); i++ {
				cur := data[i]
				cur -= 0x48
				cur = ^cur
				cur = rollLeft(cur, int(dataLength))
				nextRemember := cur
				cur ^= remember
				remember = nextRemember
				cur -= dataLength
				cur = rollRight(cur, 3)
				data[i] = cur
				dataLength--
			}
		} else {
			for i := len(data) - 1; i >= 0; i-- {
				cur := data[i]
				cur = rollLeft(cur, 3)
				cur ^= 0x13
				nextRemember := cur
				cur ^= remember
				remember = nextRemember
				cur -= dataLength
				cur = rollRight(cur, 4)
				data[i] = cur
				dataLength--
			}
		}
	}
	return data
}
