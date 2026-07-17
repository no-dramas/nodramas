# This module exists to be deleted.
#
# tests/cases.sh removes it from the fixture mid-run and re-runs the playbook, to
# prove `prune: true` on the shell tree takes it off the machine too. Without a
# module to delete, the prune rule has nothing to bite and quietly stops being
# tested — which is exactly the rot the fixture exists to prevent.
#
# It must stay a harmless no-op: it is sourced on every shell start until the
# moment the suite deletes it.

export NODRAMAS_FIXTURE_DOOMED=1
