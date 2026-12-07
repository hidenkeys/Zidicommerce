import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { ProposalReview } from './ProposalReview';
import { assistantApi, type Proposal } from './api';
vi.mock('./api', () => ({ assistantApi: { applyProposal: vi.fn(), rejectProposal: vi.fn() } }));
const base = { id: 'draft', status: 'pending' as const, summary: 'Review these changes.', permission: 'staff.update', result: null, created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 3600000).toISOString() };
describe('Team and knowledge proposal review', () => {
  it('shows invitation identity, role, stores and requires explicit confirmation', async () => {
    const proposal: Proposal = { ...base, kind: 'member_invite', payload: { email: 'ada@example.com', first_name: 'Ada', last_name: 'Obi', role: 'store_staff', stores: ['Lekki'] } };
    vi.mocked(assistantApi.applyProposal).mockResolvedValue({ proposal: { ...proposal, status: 'applied' }, result: {} });
    render(<ProposalReview proposal={proposal} />);
    expect(screen.getByText('Ada Obi')).toBeInTheDocument(); expect(screen.getByText('ada@example.com')).toBeInTheDocument(); expect(screen.getByText(/Lekki/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }));
    expect(assistantApi.applyProposal).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Confirm apply' }));
    await waitFor(() => expect(assistantApi.applyProposal).toHaveBeenCalledWith('draft', proposal.payload));
    expect(await screen.findByText('Changes applied.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Apply changes' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Discard' })).not.toBeInTheDocument();
  });
  it.each(['applied', 'rejected', 'expired'] as const)('hides actions on %s drafts', status => {
    render(<ProposalReview proposal={{ ...base, status, kind: 'knowledge_add', payload: { entries: [{ kind: 'faq', title: 'Hours', content: 'Open 9 to 9.' }] } }} />);
    expect(screen.queryByRole('button', { name: 'Apply changes' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Discard' })).not.toBeInTheDocument();
  });
  it.each(['member_update', 'member_remove'] as const)('renders readable %s details', kind => {
    render(<ProposalReview proposal={{ ...base, kind, payload: { membership_id: 'member', member_name: 'Ada Obi', email: 'ada@example.com', current_role: 'viewer', current_status: 'active', role: 'store_staff', status: 'disabled' } }} />);
    expect(screen.getByText('Ada Obi')).toBeInTheDocument();
    expect(screen.getByText(kind === 'member_remove' ? /Remove this member/ : /Access:/)).toBeInTheDocument();
  });
  it('shows knowledge content and blocks applying without permission', () => {
    render(<ProposalReview canApply={false} proposal={{ ...base, kind: 'knowledge_add', payload: { entries: [{ kind: 'returns', title: 'Returns policy', content: 'Return unopened items within seven days.' }] } }} />);
    expect(screen.getByText('Returns policy')).toBeInTheDocument(); expect(screen.getByText('Return unopened items within seven days.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply changes' })).toBeDisabled();
  });
});
