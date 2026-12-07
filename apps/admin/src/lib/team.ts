export type TeamMemberLike = { user_id?: unknown; is_owner?: unknown };

/** Why a member's role and access can't be changed from this account, or "" when they can. */
export function memberLockReason(member: TeamMemberLike, currentUserId: string) {
  if (currentUserId && String(member.user_id ?? "") === currentUserId) return "You";
  if (member.is_owner === true) return "Owner";
  return "";
}
