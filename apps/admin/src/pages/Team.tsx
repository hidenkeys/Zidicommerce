import { FormEvent, useEffect, useState } from "react";
import { apiDelete, apiGet, apiPatch, apiPost, apiPut } from "../api/client";
import { useAuth } from "../auth";
import { Badge, Card, ConfirmButton, Drawer, EmptyState, Flash, FormGrid, LoadingState, Page, SectionHeader } from "../components/ui";
import { humanStatus, roleLabel, type Row } from "../lib/format";
import { hasPermission } from "../lib/permissions";
import { memberLockReason } from "../lib/team";

type Member = Row & { id: string; user_id?: string; role?: string; status?: string; is_owner?: boolean; user?: Row };
type Store = Row & { id: string; name?: string };
type Invitation = Row & {
  id: string;
  email?: string;
  first_name?: string;
  last_name?: string;
  role?: string;
  status?: string;
  expires_at?: string;
  email_status?: string;
  email_error?: string;
};

const roles = ["merchant_admin", "store_manager", "store_staff", "support_agent", "viewer"];

const roleDescriptions: Record<string, string> = {
  merchant_admin: "Full access to the organization, configuration, people, and every store.",
  store_manager: "Runs assigned stores, including orders, catalogue, inventory, and store staff.",
  store_staff: "Handles day-to-day orders and inventory for assigned stores.",
  support_agent: "Works with customers and conversations without changing business setup.",
  viewer: "Can review permitted business information without making changes.",
};

function memberName(member: Member) {
  const user = member.user ?? {};
  return [user.first_name, user.last_name].filter(Boolean).join(" ") || String(user.email ?? "Team member");
}

function expiryCopy(value?: string) {
  if (!value) return "Expires in 7 days";
  const expires = new Date(value);
  if (Number.isNaN(expires.getTime())) return "Expires in 7 days";
  const days = Math.max(0, Math.ceil((expires.getTime() - Date.now()) / 86400000));
  if (days <= 0) return "Expired";
  if (days === 1) return "Expires in 1 day";
  return `Expires in ${days} days`;
}

function emailStatusLabel(invitation: Invitation) {
  if (invitation.email_status === "sent") return "Sent";
  if (invitation.email_status === "failed") return "Failed";
  if (invitation.email_status === "pending") return "Pending";
  return humanStatus(invitation.email_status || invitation.status);
}

export function TeamPage() {
  const { user } = useAuth();
  const canInviteStaff = hasPermission(user.role, "staff.invite");
  const canUpdateStaff = hasPermission(user.role, "staff.update");
  const canRemoveStaff = hasPermission(user.role, "staff.remove");
  const [members, setMembers] = useState<Member[]>([]);
  const [invitations, setInvitations] = useState<Invitation[]>([]);
  const [stores, setStores] = useState<Store[]>([]);
  const [invite, setInvite] = useState({ email: "", first_name: "", last_name: "", role: "store_staff" });
  const [inviteStores, setInviteStores] = useState<string[]>([]);
  const [selectedMember, setSelectedMember] = useState("");
  const [assigned, setAssigned] = useState<string[]>([]);
  const [message, setMessage] = useState("");
  const [flash, setFlash] = useState("");
  const [inviteOpen, setInviteOpen] = useState(false);
  const [sending, setSending] = useState(false);
  const [loading, setLoading] = useState(true);

  async function load() {
    try {
      const [memberResponse, storeResponse, invitationResponse] = await Promise.all([
        apiGet<Member[]>("/organizations/current/members"),
        apiGet<Store[]>("/stores"),
        apiGet<Invitation[]>("/organizations/current/invitations"),
      ]);
      setMembers(memberResponse.data);
      setStores(storeResponse.data);
      setInvitations(invitationResponse.data);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not load team");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    const refresh = () => { void load(); };
    window.addEventListener("zidi:applied", refresh);
    return () => window.removeEventListener("zidi:applied", refresh);
  }, []);

  useEffect(() => {
    async function loadAssignments() {
      if (!selectedMember) return;
      const response = await apiGet<Row[]>(`/organizations/current/members/${selectedMember}/stores`);
      setAssigned(response.data.map((row) => String(row.store_id ?? (row.store as Row | undefined)?.id ?? row.id)));
    }
    void loadAssignments();
  }, [selectedMember]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    setSending(true);
    setMessage("");
    setFlash("");
    const payload = { ...invite, store_ids: inviteStores };
    try {
      await apiPost<Invitation>("/organizations/current/invitations", payload);
      setFlash(`Invitation sent · ${invite.email} · ${roleLabel(invite.role)} · Expires in 7 days`);
      setInvite({ email: "", first_name: "", last_name: "", role: "store_staff" });
      setInviteStores([]);
      setInviteOpen(false);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Invitation could not be sent");
    } finally {
      setSending(false);
      await load();
    }
  }

  async function resend(invitation: Invitation) {
    setMessage("");
    setFlash("");
    try {
      await apiPost<Invitation>(`/organizations/current/invitations/${invitation.id}/resend`, {});
      setFlash(`Invitation sent · ${invitation.email} · ${roleLabel(String(invitation.role ?? ""))} · Expires in 7 days`);
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Invitation could not be sent");
    } finally {
      await load();
    }
  }

  async function updateMember(id: string, payload: Row) {
    setMessage("");
    setFlash("");
    try {
      await apiPatch<Row>(`/organizations/current/members/${id}`, payload);
      setFlash("Team member updated.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Team member could not be updated");
    } finally {
      await load();
    }
  }

  async function removeMember(member: Member) {
    setMessage("");
    setFlash("");
    try {
      await apiDelete<Row>(`/organizations/current/members/${member.id}`);
      setFlash(`${memberName(member)} was removed from the workspace.`);
      if (selectedMember === member.id) setSelectedMember("");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Team member could not be removed");
    } finally {
      await load();
    }
  }

  async function saveAccess() {
    await apiPut<Row[]>(`/organizations/current/members/${selectedMember}/stores`, { store_ids: assigned });
    setFlash("Store access updated.");
  }

  function toggle(list: string[], id: string) {
    return list.includes(id) ? list.filter((item) => item !== id) : [...list, id];
  }

  const pendingInvites = invitations.filter((invitation) => invitation.status === "pending");

  return (
    <Page title="Team" description="Manage your people, roles and store access." actions={canInviteStaff ? <button className="primary" type="button" onClick={() => setInviteOpen(true)}>Invite teammate</button> : undefined}>
      <Flash message={message} />
      <Flash message={flash} tone="success" />
      {canInviteStaff ? <Drawer open={inviteOpen} title="Invite teammate" onClose={() => setInviteOpen(false)}><Flash message={message} /><FormGrid onSubmit={submit}>
        <label>First name<input value={invite.first_name} onChange={(event) => setInvite({ ...invite, first_name: event.target.value })} required /></label>
        <label>Last name<input value={invite.last_name} onChange={(event) => setInvite({ ...invite, last_name: event.target.value })} /></label>
        <label>Email<input type="email" value={invite.email} onChange={(event) => setInvite({ ...invite, email: event.target.value })} required /></label>
        <label>Role
          <select value={invite.role} onChange={(event) => setInvite({ ...invite, role: event.target.value })}>
            {roles.map((role) => <option key={role} value={role}>{roleLabel(role)}</option>)}
          </select>
          <span className="field-help">{roleDescriptions[invite.role]}</span>
        </label>
        <div className="full">
          <p className="help-text">Store access (for managers and staff)</p>
          {stores.length === 0 ? <p className="muted">Add a store first.</p> : stores.map((store) => (
            <label key={store.id} className="inline-check">
              <input type="checkbox" checked={inviteStores.includes(store.id)} onChange={() => setInviteStores(toggle(inviteStores, store.id))} />
              {store.name}
            </label>
          ))}
        </div>
        <div className="full"><button type="submit" disabled={sending}>{sending ? "Sending..." : "Send invitation"}</button></div>
      </FormGrid></Drawer> : <p className="read-only-note">Team membership and roles are read-only for your account.</p>}
      <Card>
        <SectionHeader title="Pending invitations" description="Invitations expire after seven days and can be sent again." />
        {loading ? <LoadingState label="Loading invitations" /> : pendingInvites.length === 0 ? (
          <EmptyState title="No pending invitations" body="Invited people appear here until they accept." />
        ) : (
          <div className="table-wrap" style={{ border: 0, margin: 0 }}>
            <table>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Email</th>
                  <th>Role</th>
                  <th>Email status</th>
                  <th>Expiry</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                {pendingInvites.map((invitation) => (
                  <tr key={invitation.id}>
                    <td>{[invitation.first_name, invitation.last_name].filter(Boolean).join(" ") || "—"}</td>
                    <td>{invitation.email}</td>
                    <td>{roleLabel(String(invitation.role ?? ""))}</td>
                    <td>
                      <Badge tone={invitation.email_status === "sent" ? "success" : invitation.email_status === "failed" ? "warning" : "neutral"}>{emailStatusLabel(invitation)}</Badge>
                      {invitation.email_status === "failed" && invitation.email_error ? <p className="muted">{invitation.email_error}</p> : null}
                    </td>
                    <td>{expiryCopy(invitation.expires_at)}</td>
                    <td>{canInviteStaff ? <button type="button" onClick={() => void resend(invitation)}>Resend invitation</button> : null}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <Card>
        <SectionHeader title="Team members" description="Roles control what each person can see and change." />
        {loading ? <LoadingState label="Loading team" /> : members.length === 0 ? (
          <EmptyState title="No team members" body="Invite the people who take orders or handle support." />
        ) : (
          <div className="table-wrap" style={{ border: 0, margin: 0 }}>
            <table>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Email</th>
                  <th>Role</th>
                  <th>Status</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                {members.map((member) => { const locked = memberLockReason(member, String(user.id ?? "")); return (
                  <tr key={member.id} className={selectedMember === member.id ? "selected-row" : undefined}>
                    <td><button type="button" className="table-record-link" onClick={() => setSelectedMember(member.id)} aria-label={`View team member ${memberName(member)}`}>{memberName(member)}</button></td>
                    <td>{String(member.user?.email ?? "")}</td>
                    <td>
                      {canUpdateStaff && !locked ? <select aria-label={`Role for ${memberName(member)}`} value={String(member.role ?? "viewer")} onChange={(event) => void updateMember(member.id, { role: event.target.value })}>
                        {roles.map((role) => <option key={role} value={role}>{roleLabel(role)}</option>)}
                      </select> : <>{roleLabel(String(member.role ?? "viewer"))}{locked ? <> <Badge tone="neutral">{locked}</Badge></> : null}</>}
                    </td>
                    <td><Badge tone={member.status === "active" ? "success" : "warning"}>{humanStatus(member.status)}</Badge></td>
                    <td>
                      {canUpdateStaff && !locked ? member.status === "disabled" ? (
                        <button type="button" onClick={() => void updateMember(member.id, { status: "active" })}>Reactivate</button>
                      ) : (
                        <ConfirmButton label="Deactivate" confirm={`${memberName(member)} will lose access until reactivated.`} onConfirm={() => void updateMember(member.id, { status: "disabled" })} tone="danger" />
                      ) : null}
                      {canRemoveStaff && !locked ? (
                        <ConfirmButton label="Remove" confirm={`${memberName(member)} will be removed from this workspace. You can invite them again later.`} onConfirm={() => void removeMember(member)} tone="danger" />
                      ) : null}
                    </td>
                  </tr>
                ); })}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <Drawer open={Boolean(selectedMember)} title="Store access" onClose={() => setSelectedMember("")}>
        <Flash message={message} />
        <SectionHeader title="Store access" description="Choose the locations this person can work in. Organization administrators retain access to every store." />
        {selectedMember ? <p><strong>{memberName(members.find((member) => member.id === selectedMember) ?? { id: "" })}</strong> · {roleLabel(String(members.find((member) => member.id === selectedMember)?.role ?? "viewer"))}</p> : null}
        <div className="store-access-grid">
          {stores.map((store) => (
            <label key={store.id} className="selection-row">
              <input type="checkbox" disabled={!canUpdateStaff} checked={assigned.includes(store.id)} onChange={() => setAssigned(toggle(assigned, store.id))} />
              <span><strong>{store.name}</strong><small>{assigned.includes(store.id) ? "Access granted" : "No access"}</small></span>
            </label>
          ))}
        </div>
        <div className="page-actions" style={{ marginTop: 12 }}>
          {canUpdateStaff ? <button type="button" className="primary" onClick={() => void saveAccess()}>Save access</button> : null}
        </div>
      </Drawer>
    </Page>
  );
}
