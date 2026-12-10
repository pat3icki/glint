package glint

type Voucher struct {
	Token        int64
	Serial       uint64
	GlintType    string
	Address      string
	Denomination uint64
	Currency     string
}

type Organisation struct {
	Name            string
	SerialShortCode [4]byte
}
