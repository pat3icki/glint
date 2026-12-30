package glintdough

import (
	"context"
	"crypto/ecdsa"
	"log"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	ethsimulated "github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/pat3icki/glint/flavours/simulated"
	"github.com/pat3icki/glint/pkg/blockchain"
)

type Tester struct {
	Deployer               *Deployer
	Plugin                 blockchain.Plugin
	FeesDistinationAddress *ecdsa.PrivateKey
	Client                 ethsimulated.Client
	Backend                *ethsimulated.Backend
	Wallets                *simulated.Wallets
}

var Main *Tester

func TestMain(m *testing.M) {
	Main = new(Tester)
	logger := log.Default()

	key, err := crypto.GenerateKey()
	if err != nil {
		logger.Fatalf("GenerateKey: %v", err)
	}

	wallet, err := simulated.DefaultWallets()()
	if err != nil {
		logger.Fatalf("Wallets: %v", err)
	}
	Main.Wallets = wallet

	deployer := &Deployer{
		Constructor: DeployConstructor{
			URI:                    "api",
			FeesDistinationAddress: crypto.PubkeyToAddress(key.PublicKey),
		},
	}
	Main.Deployer = deployer

	client, backend, bPlugin := simulated.New(context.Background(), &simulated.Config{
		Log:     logger,
		Flavour: deployer,
		Wallets: func() (*simulated.Wallets, error) { return wallet, nil },
	})
	Main.Backend = backend
	Main.Client = client
	Main.Plugin = bPlugin

	code := m.Run()
	_ = backend.Close()
	os.Exit(code)
}
