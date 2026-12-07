import { vi, it, expect } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { KnowledgePage } from './Knowledge';
import { apiGet, apiPost } from '../api/client';
vi.mock('../auth', () => ({ useAuth: () => ({ user: { role: 'merchant_admin' } }) }));
vi.mock('../api/client', () => ({ apiGet: vi.fn(), apiPost: vi.fn(), apiPatch: vi.fn(), apiDelete: vi.fn() }));
it('approves all pending document chunks and refreshes knowledge', async () => {
  const source = { id: 'source', title: 'Delivery handbook', source_type: 'upload', status: 'review_required', review_required_chunk_count: 1, chunks: [{ id: 'chunk', status: 'review_required' }] };
  vi.mocked(apiGet).mockImplementation(async path => ({ data: path === '/document-sources' ? [source] : [] }) as never);
  vi.mocked(apiPost).mockResolvedValue({ data: { ...source, chunks: [{ id: 'chunk', title: 'Delivery', content: 'Two days', status: 'approved' }] } });
  render(<MemoryRouter><KnowledgePage /></MemoryRouter>);
  fireEvent.click(await screen.findByRole('tab', { name: /Documents/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Approve all' }));
  await waitFor(() => expect(apiPost).toHaveBeenCalledWith('/document-sources/source/approve-all', {}));
  expect(await screen.findByText('1 chunk approved into active knowledge.')).toBeInTheDocument();
  expect(vi.mocked(apiGet).mock.calls.filter(([path]) => path === '/knowledge-entries').length).toBeGreaterThan(1);
});
