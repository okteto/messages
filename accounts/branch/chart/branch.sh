#!/bin/sh
# Manages the branches of the accounts database, with the connection settings of psql.
#
#   branch.sh create <key>   create the branch of a divert key, unless it exists
#   branch.sh reset <key>    create it again, from the current data of the shared database
#   branch.sh drop <key>     delete it
#   branch.sh refresh        copy the shared database to the golden database
set -eu -o pipefail

shared=accounts
golden=accounts_golden

sql() { psql -qAtX -v ON_ERROR_STOP=1 -d "$shared" "$@"; }

# The same rule as BranchName in internal/store/branches.go.
branch_name() {
	name="accounts__$1"
	if [ "$(printf %s "$name" | wc -c)" -gt 63 ]; then
		name="accounts__$(printf %s "$1" | sha256sum | cut -c1-40)"
	fi
	echo "$name"
}

exists() { [ "$(echo "SELECT count(*) FROM pg_database WHERE datname = :'name'" | sql -v name="$1")" = 1 ]; }

# Waits for the other runs of this script, such as the one of another developer
# who creates a branch at the same time. The lock ends with the script, which
# closes the session that has it.
lock() {
	dir="$(mktemp -d)"
	mkfifo "$dir/session"
	sql -o /dev/null <"$dir/session" &
	exec 3>"$dir/session"
	printf 'SELECT pg_advisory_lock(7003);\n\\! touch %s/locked\n' "$dir" >&3
	until [ -e "$dir/locked" ]; do
		kill -0 $! 2>/dev/null || exit 1
		sleep 0.2
	done
}

# PostgreSQL can't clone a database that has connections, so branches are
# created from a copy. pg_dump doesn't interrupt the shared database.
refresh() {
	sql -c "DROP DATABASE IF EXISTS ${golden}_new" -c "CREATE DATABASE ${golden}_new"
	pg_dump "$shared" | psql -qX -v ON_ERROR_STOP=1 -1 -d "${golden}_new" >/dev/null
	# Leave no maintenance pending: each branch would do it on its own, and copy the blocks it writes.
	psql -qX -d "${golden}_new" -c "VACUUM (FREEZE, ANALYZE)"
	sql -c "ALTER DATABASE ${golden}_new ALLOW_CONNECTIONS false" \
		-c "DROP DATABASE IF EXISTS $golden" \
		-c "ALTER DATABASE ${golden}_new RENAME TO $golden"
}

create() {
	name="$(branch_name "$1")"
	if exists "$name"; then
		echo "the branch $name already exists"
		return
	fi
	exists "$golden" || refresh
	# With "clone", the branch shares its blocks with the golden database in a
	# filesystem with reflinks, such as XFS. In other filesystems it's a full copy.
	sql -v name="$name" <<-SQL
		SET file_copy_method = clone;
		CREATE DATABASE :"name" TEMPLATE $golden STRATEGY FILE_COPY;
	SQL
	echo "created the branch $name"
}

# The key is recorded first: the accounts services reject its requests for a
# while, so a message that is still in a queue isn't charged to the shared database.
drop() {
	# The Shared Namespace can be deleted first. Without this check, the namespace
	# of the branch couldn't be deleted.
	if ! pg_isready -q -t 10; then
		echo "the shared database isn't available: there is no branch to delete"
		return
	fi
	sql -v name="$(branch_name "$1")" -v key="$1" <<-SQL
		INSERT INTO deleted_branches (key) VALUES (:'key') ON CONFLICT (key) DO UPDATE SET deleted_at = now();
		DROP DATABASE IF EXISTS :"name" WITH (FORCE);
	SQL
	echo "deleted the branch $(branch_name "$1")"
}

case "${1:-}" in
create) lock && create "$2" ;;
drop) drop "$2" ;;
reset) lock && refresh && drop "$2" && create "$2" ;;
refresh) lock && refresh ;;
*)
	sed -n '2,7s/^# \{0,1\}//p' "$0" >&2
	exit 2
	;;
esac
