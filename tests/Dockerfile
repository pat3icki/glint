# Local live-testing stack: PostgreSQL + Anvil (Foundry).
#
# This image contains only the two servers. Go tests run on the host and read
# these settings from this file (or from environment overrides) through the
# github.com/pat3icki/glint/tests package. Changing a password here changes it
# for the whole live suite without touching any Go test.
FROM ghcr.io/foundry-rs/foundry:latest AS foundry

FROM postgres:16

COPY --from=foundry /usr/local/bin/anvil /usr/local/bin/anvil
COPY --from=foundry /usr/local/bin/cast /usr/local/bin/cast
COPY docker-entrypoint.sh /usr/local/bin/glint-entrypoint.sh
RUN chmod +x /usr/local/bin/glint-entrypoint.sh

ENV POSTGRES_USER=glint \
    POSTGRES_PASSWORD=glint \
    POSTGRES_DB=glint_live \
    POSTGRES_PORT=5432 \
    PGPORT=5432 \
    ANVIL_PORT=8545 \
    ANVIL_CHAIN_ID=31337 \
    ANVIL_MNEMONIC="test test test test test test test test test test test junk" \
    ANVIL_ACCOUNT_INDEX=0 \
    ANVIL_WALLETS=10

EXPOSE 5432 8545

ENTRYPOINT ["/usr/local/bin/glint-entrypoint.sh"]
CMD ["postgres"]
