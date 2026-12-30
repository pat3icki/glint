// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"golang.org/x/crypto/pbkdf2"
)

var secp256k1N = crypto.S256().Params().N

// Wallet pairs a freshly generated secp256k1 private key with its Ethereum
// address.
type Wallet struct {
	PrivateKey *ecdsa.PrivateKey
	Address    common.Address
}

// Transactor returns a signer for w using the chain ID reported by Anvil.
func (w Wallet) Transactor(ctx context.Context) (*bind.TransactOpts, error) {
	if w.PrivateKey == nil {
		return nil, errors.New("tests: wallet has no private key")
	}
	client, err := GetEthClient(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	chainID, err := client.ChainID(ctx)
	if err != nil {
		return nil, fmt.Errorf("tests: query chain id: %w", err)
	}
	auth, err := bind.NewKeyedTransactorWithChainID(w.PrivateKey, chainID)
	if err != nil {
		return nil, fmt.Errorf("tests: new transactor: %w", err)
	}
	auth.Context = ctx
	return auth, nil
}

// GenerateWallet creates a new random Ethereum wallet.
func GenerateWallet(ctx context.Context) (Wallet, error) {
	if err := ctx.Err(); err != nil {
		return Wallet{}, err
	}
	key, err := crypto.GenerateKey()
	if err != nil {
		return Wallet{}, fmt.Errorf("tests: generate wallet key: %w", err)
	}
	return Wallet{
		PrivateKey: key,
		Address:    crypto.PubkeyToAddress(key.PublicKey),
	}, nil
}

// GenerateWallets creates ANVIL_WALLETS random Ethereum wallets (default 10,
// as declared in Dockerfile). Random wallets have no ETH on Anvil until funded.
func GenerateWallets(ctx context.Context) ([]Wallet, error) {
	count := walletCount()
	wallets := make([]Wallet, 0, count)
	for i := 0; i < count; i++ {
		w, err := GenerateWallet(ctx)
		if err != nil {
			return nil, err
		}
		wallets = append(wallets, w)
	}
	return wallets, nil
}

// GenerateWalletFromMnemonic derives the wallet at ANVIL_ACCOUNT_INDEX from
// ANVIL_MNEMONIC (BIP39/BIP32 path m/44'/60'/0'/0/<index>). It is one of
// Anvil's pre-funded dev accounts on the local chain.
func GenerateWalletFromMnemonic(ctx context.Context) (Wallet, error) {
	return walletFromMnemonicIndex(ctx, accountIndex())
}

// GenerateWalletsFromMnemonic derives ANVIL_WALLETS wallets from
// ANVIL_MNEMONIC, starting at ANVIL_ACCOUNT_INDEX. These match Anvil's
// pre-funded dev accounts (ANVIL_WALLETS accounts, 10,000 ETH each by default).
func GenerateWalletsFromMnemonic(ctx context.Context) ([]Wallet, error) {
	count := walletCount()
	start := accountIndex()
	wallets := make([]Wallet, 0, count)
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		w, err := walletFromMnemonicIndex(ctx, start+i)
		if err != nil {
			return nil, err
		}
		wallets = append(wallets, w)
	}
	return wallets, nil
}

func walletFromMnemonicIndex(ctx context.Context, index int) (Wallet, error) {
	if err := ctx.Err(); err != nil {
		return Wallet{}, err
	}
	keyBytes, err := keyFromMnemonic(mnemonic(), index)
	if err != nil {
		return Wallet{}, fmt.Errorf("tests: derive mnemonic wallet %d: %w", index, err)
	}
	key, err := crypto.ToECDSA(keyBytes)
	if err != nil {
		return Wallet{}, fmt.Errorf("tests: mnemonic wallet %d private key: %w", index, err)
	}
	return Wallet{
		PrivateKey: key,
		Address:    crypto.PubkeyToAddress(key.PublicKey),
	}, nil
}

type hdKey struct {
	key       []byte
	chainCode []byte
}

// keyFromMnemonic derives the private key for Anvil account accountIndex using
// BIP39 + BIP32 over path m/44'/60'/0'/0/<accountIndex>.
func keyFromMnemonic(phrase string, accountIndex int) ([]byte, error) {
	seed := pbkdf2.Key([]byte(strings.Join(strings.Fields(phrase), " ")), []byte("mnemonic"), 2048, 64, sha512.New)
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	_, _ = mac.Write(seed)
	sum := mac.Sum(nil)
	master := &hdKey{key: sum[:32], chainCode: sum[32:]}
	if err := validateKey(master.key); err != nil {
		return nil, err
	}

	path := []uint32{44 + 0x80000000, 60 + 0x80000000, 0x80000000, 0, uint32(accountIndex)}
	for _, index := range path {
		var err error
		master, err = master.derive(index)
		if err != nil {
			return nil, err
		}
	}
	return master.key, nil
}

func (k *hdKey) derive(index uint32) (*hdKey, error) {
	var data []byte
	if index >= 0x80000000 {
		data = append(data, 0x00)
		data = append(data, k.key...)
	} else {
		x, y := crypto.S256().ScalarBaseMult(k.key)
		compressed := make([]byte, 33)
		if y.Bit(0) == 0 {
			compressed[0] = 0x02
		} else {
			compressed[0] = 0x03
		}
		x.FillBytes(compressed[1:])
		data = append(data, compressed...)
	}
	var idx [4]byte
	binary.BigEndian.PutUint32(idx[:], index)
	data = append(data, idx[:]...)

	mac := hmac.New(sha512.New, k.chainCode)
	_, _ = mac.Write(data)
	sum := mac.Sum(nil)

	il := new(big.Int).SetBytes(sum[:32])
	if il.Cmp(secp256k1N) >= 0 {
		return nil, errors.New("tests: invalid BIP32 child key")
	}
	child := new(big.Int).Add(il, new(big.Int).SetBytes(k.key))
	child.Mod(child, secp256k1N)
	if child.Sign() == 0 {
		return nil, errors.New("tests: zero BIP32 child key")
	}
	childKey := make([]byte, 32)
	child.FillBytes(childKey)
	return &hdKey{key: childKey, chainCode: sum[32:]}, nil
}

func validateKey(key []byte) error {
	n := new(big.Int).SetBytes(key)
	if n.Sign() == 0 || n.Cmp(secp256k1N) >= 0 {
		return errors.New("tests: invalid BIP32 master key")
	}
	return nil
}

// GetTransactor returns an Anvil account transactor (default account #0),
// using the mnemonic and account index from Dockerfile and the chain ID
// reported by the running Anvil node.
func GetTransactor(ctx context.Context) (*bind.TransactOpts, error) {
	w, err := GenerateWalletFromMnemonic(ctx)
	if err != nil {
		return nil, err
	}
	return w.Transactor(ctx)
}
