package main

// The Wahoo incline service, offered only while Wahoo emulation is on.

func wahoo(u uint16) [16]byte {
	return [16]byte{0xA0, 0x26, byte(u >> 8), byte(u), 0x0A, 0x7D, 0x4A, 0xB3, 0x97, 0xFA, 0xF1, 0x50, 0x0F, 0x9F, 0xEB, 0x8B}
}

func (t *table) addWahoo() {
	t.service(reverse(wahoo(0xEE0E)),
		chr{uuid: 0xE03D, prop: propRead | propWriteNR | propWrite | propNotify, wahoo: true},
		chr{uuid: 0xE03E, prop: propWriteNR | propWrite | propIndicate, wahoo: true})
}
