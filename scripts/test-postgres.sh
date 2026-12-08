#!/bin/sh
# Run from the repository root with Goose, Go and PostgreSQL client tools on PATH.
# libpq PG* settings select the test server. The role needs CREATEDB.
set -eu
db="debt_bot_test_$$"
createdb --maintenance-db=postgres "$db"
trap 'dropdb --maintenance-db=postgres "$db"' EXIT
export PGDATABASE="$db" GOOSE_DRIVER=postgres GOOSE_DBSTRING="dbname=$db"
export GOOSE_MIGRATION_DIR=migrations/goose TEST_DATABASE_URL="dbname=$db"

sql() { psql -X -v ON_ERROR_STOP=1 -Atq "$@"; }
expect() {
    actual=$(sql -c "$1")
    if [ "$actual" != "$2" ]; then
        echo "Verification failed: expected '$2', got '$actual'" >&2
        exit 1
    fi
}
reject_migration() {
    if output=$(goose up 2>&1); then
        echo "Goose accepted incompatible legacy data" >&2
        exit 1
    fi
    case "$output" in
        *"ERROR: $1"*) echo "Goose rejected the fixture as expected ($1)" ;;
        *) echo "$output" >&2; exit 1 ;;
    esac
}

goose up-to 3
sql -c "INSERT INTO public.debts VALUES ('old',9,'RUB','@old',17,1,now(),now(),1);
    INSERT INTO public.receipts(id,owner_telegram_id,chat_id,telegram_message_id,file_id,status)
    VALUES ('00000000-0000-4000-8000-000000000001',17,17,1,'photo','recognized');
    INSERT INTO public.receipt_items(receipt_id,position,name,price_minor)
    VALUES ('00000000-0000-4000-8000-000000000001',1,'Tea',900)"
tables=$(sql -c "SELECT count(*) FROM pg_tables WHERE schemaname='public'")
goose up
expect "SELECT max(version_id) FROM goose_db_version WHERE is_applied" 4
expect "SELECT count(*) FROM pg_tables WHERE schemaname='public'" "$tables"
expect "SELECT owner_telegram_id, price_minor, revision, debt_id IS NULL, claimed_by_telegram_id IS NULL FROM receipts JOIN receipt_items ON receipt_id=receipts.id" '17|900|1|t|t'
expect "SELECT amount FROM debts WHERE debt_id='old'" 9
if sql -c "UPDATE receipt_items SET debt_id='old'" 2>/dev/null; then exit 1; fi
if sql -c "UPDATE receipt_items SET claimed_by_telegram_id=18,debt_id='missing'" 2>/dev/null; then exit 1; fi
sql -c "UPDATE receipt_items SET claimed_by_telegram_id=18,debt_id='old'"
if sql -c "DELETE FROM debts WHERE debt_id='old'" 2>/dev/null; then exit 1; fi
if goose down 2>/dev/null; then exit 1; fi
expect "SELECT debt_id FROM receipt_items" old
sql -c "DELETE FROM receipt_items WHERE debt_id='old'"
goose down
goose up
goose down-to 0
expect "SELECT to_regclass('public.debts') IS NULL" t

sql -f migrations/init_table.sql
sql -c "INSERT INTO public.debts VALUES
    ('active', 100, 'RUB', '@Alex', 1, 1, now(), now(), 3),
    ('paid', 20, 'RUB', '@Alex', 1, 2, now(), now(), 2)"
sql -c "ALTER INDEX debtor_collector_status__idx RENAME TO wrong_idx"
reject_migration 'Legacy public.debts primary key or active-debt unique index differs'
expect "SELECT max(version_id) FROM goose_db_version WHERE is_applied" 0
sql -c "ALTER INDEX wrong_idx RENAME TO debtor_collector_status__idx"
sql -c "INSERT INTO public.debts SELECT 'collision',amount,currency,'@alex',collector_id,status,created_ts,updated_ts,version FROM public.debts WHERE debt_id='active'"
reject_migration 'Active legacy nicknames collide'
expect "SELECT debtor_id FROM public.debts WHERE debt_id='active'" "@Alex"
sql -c "DELETE FROM public.debts WHERE debt_id='collision'"
for invalid in 'amount=NULL' 'amount=0' 'currency=NULL' 'status=7' 'version=0'; do
    sql -c "UPDATE public.debts SET $invalid WHERE debt_id='paid'"
    reject_migration 'Invalid legacy debt'
    expect "SELECT max(version_id) FROM goose_db_version WHERE is_applied" 1
    sql -c "UPDATE public.debts SET amount=20,currency='RUB',status=2,version=2 WHERE debt_id='paid'"
done

goose up
history=$(sql -c "SELECT count(*) FROM goose_db_version")
goose up
expect "SELECT count(*) FROM goose_db_version" "$history"
expect "SELECT debt_id, amount, debtor_id, status, version FROM public.debts ORDER BY debt_id" "active|100|@alex|1|3
paid|20|@alex|2|2"

go test -count=1 -v ./...
