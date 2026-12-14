// Forgets the loaded household when the signed-in user changes, so one user's household is never shown to the next
// person who signs in in the same tab.
export function setupHouseholdReset(): void {
  const user = useSupabaseUser();
  const { clear: clearHousehold } = useHousehold();
  const { clear: clearInvite } = useHouseholdInvite();

  watch(
    () => user.value?.id,
    () => {
      clearHousehold();
      clearInvite();
    },
  );
}
