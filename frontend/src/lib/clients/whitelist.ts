export function whitelistSelection(
  enabled: boolean,
  profiles: { id: number }[],
  attached: number[] = [],
): number[] {
  if (!enabled) return [];
  return profiles.length > 0 ? profiles.map((profile) => profile.id) : attached;
}
