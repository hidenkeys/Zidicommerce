import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { BusinessKnowledgeAdd } from './BusinessKnowledgeAdd';
import { apiPost } from '../api/client';
vi.mock('../api/client', () => ({ apiPost: vi.fn() }));
beforeEach(() => vi.clearAllMocks());
describe('Add business knowledge', () => {
  it('saves typed knowledge with immediate approval by default and reports counts', async () => {
    vi.mocked(apiPost).mockResolvedValue({ data: { id: 'source', chunks: [{ status: 'approved' }], active_linked_knowledge_count: 1 } });
    const onAdded = vi.fn(); render(<BusinessKnowledgeAdd onAdded={onAdded} />);
    expect(screen.getByRole('checkbox')).toBeChecked();
    fireEvent.change(screen.getByLabelText('Knowledge title'), { target: { value: 'Delivery' } });
    fireEvent.change(screen.getByLabelText('Business knowledge'), { target: { value: 'We deliver within two days.' } });
    fireEvent.change(screen.getByLabelText('Knowledge kind'), { target: { value: 'delivery' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save business knowledge' }));
    await waitFor(() => expect(apiPost).toHaveBeenCalledWith('/document-sources', expect.objectContaining({ title: 'Delivery', raw_text: 'We deliver within two days.', kind: 'delivery', auto_approve: true })));
    await waitFor(() => expect(onAdded).toHaveBeenCalledWith('1 document added. 1 knowledge entry ready to use.'));
  });
  it('uploads chosen files as base64 and can request review', async () => {
    vi.mocked(apiPost).mockResolvedValue({ data: [{ id: 'source', chunks: [{ status: 'review_required' }] }] });
    const onAdded = vi.fn(); render(<BusinessKnowledgeAdd onAdded={onAdded} />);
    fireEvent.click(screen.getByRole('button', { name: 'Upload documents' }));
    fireEvent.change(screen.getByLabelText('Documents'), { target: { files: [new File(['Our policy'], 'policy.txt', { type: 'text/plain' }), new File(['# FAQ'], 'faq.md')] } });
    expect(screen.getByText('policy.txt (1 KB)')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('checkbox'));
    fireEvent.click(screen.getByRole('button', { name: 'Upload and save' }));
    await waitFor(() => expect(apiPost).toHaveBeenCalledWith('/document-sources/upload', { files: [{ name: 'policy.txt', data: btoa('Our policy') }, { name: 'faq.md', data: btoa('# FAQ') }], kind: undefined, auto_approve: false }));
    await waitFor(() => expect(onAdded).toHaveBeenCalledWith('1 document added. 1 chunk awaiting review.'));
  });
  it('keeps content and shows server feedback when saving fails', async () => {
    vi.mocked(apiPost).mockRejectedValue(new Error('Document has no selectable text.'));
    render(<BusinessKnowledgeAdd onAdded={vi.fn()} />);
    fireEvent.change(screen.getByLabelText('Knowledge title'), { target: { value: 'Terms' } });
    fireEvent.change(screen.getByLabelText('Business knowledge'), { target: { value: 'Keep this content' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save business knowledge' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Document has no selectable text.');
    expect(screen.getByLabelText('Business knowledge')).toHaveValue('Keep this content');
  });
});
