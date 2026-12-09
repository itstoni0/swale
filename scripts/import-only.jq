# This filter checks that a plan for one generated unit shows only imports.
# Arguments:
#   $id: the import ID of each import block.
#   $n: the number of import blocks.
#   $local: the address of one local resource that the plan can create, or "".
# Each resource change must be a no-op, the create of $local, or a provider-only update.

# changed_keys lists each attribute name with a different value before and after the change.
def changed_keys:
  (.change.before // {}) as $b
  | (.change.after // {}) as $a
  | [($a | keys[]), ($b | keys[])] | unique | map(select($a[.] != $b[.]));

# known_after is true when the plan knows each value after the change.
def known_after:
  [(.change.after_unknown // {}) | .. | select(. == true)] | length == 0;

# provider_only_update is the one update that the check allows.
# The provider does not read force_new_deployment or wait_for_steady_state on the import of aws_ecs_service.
# Thus each value is null after the import, and the unit value false plans an update.
# The update must change only these two attributes, each from null to false.
def provider_only_update:
  .type == "aws_ecs_service"
  and .change.actions == ["update"]
  and .change.importing != null
  and known_after
  and ((.change.before // {}) as $b
    | (.change.after // {}) as $a
    | changed_keys
    | length > 0 and all(.[];
        (. == "force_new_deployment" or . == "wait_for_steady_state")
        and $b[.] == null and $a[.] == false));

([.resource_changes[] | select(.change.importing) | .change.importing.id] == [range($n) | $id])
and all(.resource_changes[];
  .change.actions == ["no-op"]
  or ($local != "" and .address == $local and .change.actions == ["create"])
  or provider_only_update)
