import type { ModelCapabilities, ModelListedPrice } from '../bridge/modelCapabilities';
import type { RouteModelChoice } from './routeModelChoice';

export interface ComposerModelOption {
    readonly key: string;
    readonly accountId: string;
    readonly shortname: string;
    readonly routeId: string;
    readonly routeLabel: string;
    readonly modelId: string;
    readonly label: string;
    readonly mode?: 'ordinary' | 'native_agent';
    readonly routeModel?: RouteModelChoice;
    readonly unavailableReason?: string;
    readonly modelNote?: string;
    /** A longer explanation, shown as the row's tooltip and never in the row itself. */
    readonly detail?: string;
    readonly capabilities?: ModelCapabilities;
    readonly line?: string;
    readonly releasedAt?: string;
    readonly createdAt?: string;
    /** Context length (input tokens) the listing reports; undefined is unknown. */
    readonly inputTokenLimit?: number;
    readonly listedPrice?: ModelListedPrice;
    /** For a route pool or Auto: the effort each member declares (the host's pool state; "" inherits, "auto" follows the level). */
    readonly poolEffort?: readonly string[];
    /** Set only when the current route inventory does NOT confirm this choice. */
    readonly inventoryStatus?: 'reading' | 'absent' | 'unavailable';
    /** One operator action shown beside the row, for example Auto's "Download jeffrpierce/gormlin-router:4b-q4_k_m (2.8 GB)". */
    readonly rowAction?: ComposerModelRowAction;
}

export interface ComposerModelRowAction {
    readonly label: string;
    /** True while the action runs: the button is shown disabled with this label. */
    readonly busy?: boolean;
    readonly run: () => void;
}

/** Sets the conversation's next-message choice; resolves to the refusal the operator should read, or null once saved. */
export type SelectRouteModel = (choice: RouteModelChoice) => Promise<string | null>;

export interface ComposerManualRoute {
    readonly routeId: string;
    readonly shortname: string;
    readonly routeLabel: string;
    readonly modes: readonly ('ordinary' | 'native_agent')[];
    readonly cause: string;
}
