import { createContext, useContext, useState, type ReactNode } from 'react';

type OpenOptions = { prompt?: string };
type ZidiContextValue = { open: boolean; activated: boolean; request?: OpenOptions & { id: number }; openZidi: (options?: OpenOptions) => void; closeZidi: () => void };
const ZidiContext = createContext<ZidiContextValue | null>(null);
export function ZidiProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [activated, setActivated] = useState(false);
  const [request, setRequest] = useState<ZidiContextValue['request']>();
  function openZidi(options?: OpenOptions) { setActivated(true); setOpen(true); if (options?.prompt) setRequest({ ...options, id: Date.now() }); }
  return <ZidiContext.Provider value={{ open, activated, request, openZidi, closeZidi: () => setOpen(false) }}>{children}</ZidiContext.Provider>;
}
export function useZidi() {
  const value = useContext(ZidiContext);
  if (!value) throw new Error('useZidi must be used inside ZidiProvider');
  return value;
}
