import type { HostClient } from '../bridge/client';
import { TEAMS_UI_RELEASED } from '../shell/releaseFeatures';
import { useTeamsController } from './useTeamsController';

export type TeamsController = ReturnType<typeof useTeamsController>;

const ignore = async (): Promise<void> => undefined;

/** What the shell holds while Teams is hidden: no state, no read, no timer. */
const HIDDEN_TEAMS: TeamsController = {
  projection: undefined, error: '', resolvedSend: null, pendingCount: 0, channel: 'broadcast', targetAgent: '', channelId: '',
  refresh: ignore, refreshDirectory: ignore, onTeamsSelectChannel: () => undefined, onTeamsHistory: () => undefined,
  onTeamsSend: ignore, onTeamsMarkRead: ignore,
};

function useHiddenTeams(_client: HostClient, _enabled: boolean, _active: boolean): TeamsController { return HIDDEN_TEAMS; }

/** Teams is hidden by decision of the project lead (releaseFeatures.ts). While it is, its controller is not mounted, so
 * it holds no state and reads nothing. TEAMS_UI_RELEASED is fixed for the life of the page, so the hook order never
 * changes between renders. */
export const useTeamsWhenReleased = TEAMS_UI_RELEASED ? useTeamsController : useHiddenTeams;
