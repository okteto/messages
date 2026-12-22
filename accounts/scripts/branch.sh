#!/bin/sh
# Manages the branches of the accounts database. It runs in the PostgreSQL
# container, with the connection settings of psql.
#
#   branch.sh refresh        copy the shared database to the golden database
#   branch.sh create <key>   create the branch of a divert key, from the golden database
#   branch.sh drop <key>     delete the branch of a divert key
set -eu -o pipefail

shared=accounts
golden=accounts_golden

sql() { psql -qAtX -v ON_ERROR_STOP=1 -d postgres "$@"; }

# The same rule as BranchName in internal/store/branches.go.
branch_name() {
	name="accounts__$1"
	if [ "$(printf %s "$name" | wc -c)" -gt 63 ]; then
		name="accounts__$(printf %s "$1" | sha256sum | cut -c1-40)"
	fi
	echo "$name"
}

case "${1:-}" in
refresh)
	# PostgreSQL can't clone a database that has connections, so branches are
	# created from a copy. pg_dump doesn't interrupt the shared database.
	sql -c "DROP DATABASE IF EXISTS ${golden}_new" -c "CREATE DATABASE ${golden}_new"
	pg_dump "$shared" | psql -qX -v ON_ERROR_STOP=1 -1 -d "${golden}_new" >/dev/null
	# Leave no maintenance pending: each branch would do it on its own, and copy the blocks it writes.
	psql -qX -d "${golden}_new" -c "VACUUM (FREEZE, ANALYZE)"
	sql -c "ALTER DATABASE ${golden}_new ALLOW_CONNECTIONS false" \
		-c "DROP DATABASE IF EXISTS $golden" \
		-c "ALTER DATABASE ${golden}_new RENAME TO $golden"
	;;
create)
	# With "clone", the branch shares its blocks with the golden database in a
	# filesystem with reflinks, such as XFS. In other filesystems it's a full copy.
	sql -v name="$(branch_name "$2")" <<-SQL
		SET file_copy_method = clone;
		CREATE DATABASE :"name" TEMPLATE $golden STRATEGY FILE_COPY;
	SQL
	;;
drop)
	sql -v name="$(branch_name "$2")" <<-SQL
		DROP DATABASE IF EXISTS :"name" WITH (FORCE);
	SQL
	;;
*)
	sed -n '2,8s/^# \{0,1\}//p' "$0" >&2
	exit 2
	;;
esac
