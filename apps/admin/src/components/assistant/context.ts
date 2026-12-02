import type { Capabilities } from './api';

export function roleChipText(capabilities: Capabilities) {
  const role = capabilities.role;
  if (role === 'platform_admin') return 'Platform admin · full access';
  if (role === 'merchant_admin') return 'Owner · full access';
  if (role === 'store_manager') return 'Store manager · your stores';
  const label = role === 'store_staff' ? 'Store staff' : role === 'support_agent' ? 'Support agent' : 'Viewer';
  return `${label} · ${capabilities.tools.some(tool => tool.mode === 'write') ? 'limited access' : 'read only'}`;
}

export function suggestedPromptsFor(page: string, capabilities?: Capabilities): string[] {
  if (!capabilities) return [];
  const has = (pattern: RegExp, mode?: 'read' | 'write') => capabilities.tools.some(tool => pattern.test(tool.name) && (!mode || tool.mode === mode));
  const prompts: string[] = [];
  if (page.startsWith('/inventory')) {
    if (has(/inventory|stock/, 'read')) prompts.push("What's running low?");
    if (has(/inventory|stock/, 'write') && capabilities.role !== 'viewer') prompts.push('Set Jollof Rice stock at Lekki to 40');
  } else if (page.startsWith('/orders')) {
    if (has(/order/, 'read')) prompts.push('Show unpaid orders', 'Find order ZC-…');
  } else if (page === '/') {
    if (has(/sales|analytics|report|order/, 'read')) prompts.push('How were sales this week?');
  } else if (page.startsWith('/catalogue')) {
    if (has(/catalogue|import/, 'write') && ['merchant_admin', 'platform_admin'].includes(capabilities.role)) prompts.push('Import my menu');
    if (has(/product.*update|update.*product|price/, 'write') && capabilities.role !== 'viewer') prompts.push('Change the price of Chapman to ₦2,500');
  } else if (page.startsWith('/stores')) {
    if (has(/store.*hours|hours.*update/, 'write') && capabilities.role !== 'viewer') prompts.push('Open Lekki 8am–10pm on Saturdays');
  }
  // Guidance is available without granting a data-changing tool.
  prompts.push('How do I connect WhatsApp?');
  return prompts;
}
