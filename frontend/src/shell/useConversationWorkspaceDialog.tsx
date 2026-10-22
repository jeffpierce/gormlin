import { useCallback, useState } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationAttachment } from '../bridge/conversationWire';
import { ConversationWorkspaceDialog, type WorkspaceTarget } from './ConversationWorkspaceDialog';

export function useConversationWorkspaceDialog(host: { client: HostClient; ready: HostReady | null;
  workspaceTarget: (id: string) => { title: string; attachment: ConversationAttachment } | null;
}) {
  const [target, setTarget] = useState<WorkspaceTarget | null>(null), [open, setOpen] = useState(false);
  const show = useCallback((id: string) => {
    const current = host.workspaceTarget(id);
    if (!current || !host.ready?.endpoint?.principal_id) return;
    setTarget({ title: current.title, scope: { conversation_id: id, attachment_id: current.attachment.attachment_id,
      expected_attachment_revision: current.attachment.attachment_revision } });
    setOpen(true);
  }, [host.workspaceTarget, host.ready?.endpoint?.principal_id]);
  const principal = host.ready?.endpoint?.principal_id;
  return { open: show, dialog: target && principal ? <ConversationWorkspaceDialog key={`${principal}:${target.scope.conversation_id}:${target.scope.attachment_id}`}
    client={host.client} principal={principal} target={target} open={open} onClose={() => setOpen(false)} /> : null };
}
