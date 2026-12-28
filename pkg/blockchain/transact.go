package blockchain

import (
	"context"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
)

func (r *Registry) EncodeTransact(method string, params any) ([]byte, error) {
	return nil, nil

}

type Method struct {
	Flavour string
	Method  string
	Params  any
}

func (r *Registry) Transact(ctx context.Context, auth *bind.TransactOpts, meth Method, params ...any) (Output, error) {
	return Output{}, ErrCallFailed
}
