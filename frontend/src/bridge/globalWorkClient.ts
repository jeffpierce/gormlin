import { SchemaGlobalWork } from './generated/globalWork.gen';
import type { GlobalWorkCounts } from './generated/globalWork.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[]) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here.
export function globalWorkRequests(request: Request) {
  return { async globalWorkCounts(): Promise<GlobalWorkCounts> { return (await request('query', SchemaGlobalWork, {}, [SchemaGlobalWork])) as GlobalWorkCounts; } };
}
