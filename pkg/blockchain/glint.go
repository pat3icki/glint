package blockchain

type Glint struct {
	flavour string
}

type MintService interface {
	Schema() ABISchema
}
