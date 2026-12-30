# Regenerates collateraltoken.go from CollateralToken.sol (OpenZeppelin ERC20).
# The intermediate ABI/BIN are kept in a temporary directory and removed after
# abigen embeds them into the Go binding.

SOLC := $(abspath $(CURDIR)/../../../contract/node_modules/.bin/solcjs)
ABIGEN ?= abigen
OUT := $(CURDIR)/.solc-out

.PHONY: all clean
all: collateraltoken.go

collateraltoken.go: CollateralToken.sol
	rm -rf $(OUT) CollateralToken.abi CollateralToken.bin
	$(SOLC) --abi --bin --optimize --optimize-runs 200 \
		--base-path ../../../contract \
		--include-path ../../../contract/node_modules \
		-o $(OUT) CollateralToken.sol
	mv $(OUT)/*_CollateralToken_sol_CollateralToken.abi $(OUT)/CollateralToken.abi
	mv $(OUT)/*_CollateralToken_sol_CollateralToken.bin $(OUT)/CollateralToken.bin
	$(ABIGEN) --abi $(OUT)/CollateralToken.abi --bin $(OUT)/CollateralToken.bin \
		--pkg collateraltoken \
		--type CollateralToken \
		--out collateraltoken.go
	rm -rf $(OUT)

clean:
	rm -rf $(OUT) CollateralToken.abi CollateralToken.bin collateraltoken.go
