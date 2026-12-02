import { Sheet } from '../ui';
import { ZidiChat, type ZidiChatProps } from './ZidiChat';
import './assistant.css';
export function ZidiAssistantSheet({ open, onClose, ...props }: ZidiChatProps & { open: boolean; onClose: () => void }) {
  return <Sheet open={open} onClose={onClose} title="Zidi" description="Your commerce assistant" size="lg">{open && <ZidiChat {...props} />}</Sheet>;
}
