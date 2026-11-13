import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import { adminErrorText } from './adminErrorText';
import './providerAccounts.css';

/*
 * The project lead's 2026-10-21 ruling "B": OpenAI's hosted image generation is an opt-in
 * per account, off by default, because OpenAI bills generated images
 * separately from the chat model's tokens. One checkbox, saved through the
 * ordinary configuration command (account_image_generation); when it is off,
 * the model is told to answer an image request with the Admin path.
 */
export function ProviderAccountImageGeneration({ client, accountId, accountLabel, value, revision, onSaved }: {
  readonly client: HostClient; readonly accountId: string; readonly accountLabel: string; readonly value: boolean;
  readonly revision: number; readonly onSaved: () => Promise<boolean>;
}) {
  const [busy, setBusy] = useState(false), [message, setMessage] = useState('');

  const save = async (next: boolean) => {
    if (busy) return;
    setBusy(true); setMessage('');
    try {
      const receipt = await client.applyConfig({ command_id: crypto.randomUUID(), expected_revision: revision,
        patch: { account_image_generation: { account_id: accountId, image_generation: next } } });
      if (receipt.outcome !== 'applied') { setMessage(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      const saved = next ? 'Image generation on for new messages.' : 'Image generation off.';
      setMessage(await onSaved() ? saved : `${saved} The account list could not refresh yet.`);
    } catch (error) { setMessage(adminErrorText(error, 'The image generation choice could not be saved.')); }
    finally { setBusy(false); }
  };

  return <span className="providerAccounts__shortname">
    <label><input type="checkbox" checked={value} disabled={busy || revision <= 0}
      aria-label={`Let models generate images on ${accountLabel}`} onChange={(event) => void save(event.target.checked)} />
      Let models generate images</label>
    <span className="providerAccounts__meta" title={value
      ? 'On: GPT-5.4 and newer models on this account can use OpenAI’s image generation tool (GPT-Image-2.6 Sunburst). Each image bills separately, by the token ($30 per million image output tokens), and is shown in the chat.'
      : 'Off (default): models on this account are told image generation is off and point you here.'}>{value
      ? 'On: models here can make images, billed separately.'
      : 'Off (default): models here are told images are off.'}</span>
    {message && <span role="status">{message}</span>}
  </span>;
}
