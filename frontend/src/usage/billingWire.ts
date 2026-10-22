/** JSON names and optional fields mirror seam.BillingSummary and its reports. */
export interface BillingSourceConfig {
  readonly id: string;
  readonly label: string;
  readonly vendor_id: string;
  readonly enabled: boolean;
  /** Environment variable name only; never a credential value. */
  readonly credential_environment: string;
  readonly organization_id?: string;
  readonly project_ids?: readonly string[];
  readonly api_key_ids?: readonly string[];
  readonly workspace_ids?: readonly string[];
}
export interface BillingMoney { readonly amount: string; readonly currency: string; }
export interface BillingRow {
  readonly window_start: string;
  readonly window_end: string;
  readonly money: BillingMoney;
  readonly dimensions: Readonly<Record<string, string>>;
}
export interface BillingReport {
  readonly id: string;
  readonly previous_report_id?: string;
  readonly source: BillingSourceConfig;
  readonly source_digest: string;
  readonly observed_organization_id?: string;
  readonly organization_sha256?: string;
  readonly observed_at: string;
  readonly window_start: string;
  readonly window_end: string;
  readonly endpoint: string;
  readonly page_sha256: readonly string[];
  readonly rows: readonly BillingRow[];
  readonly row_count: number;
  readonly rows_omitted: boolean;
  readonly totals: readonly BillingMoney[];
  readonly finality: string;
  readonly excluded_scope?: string;
}
export interface BillingReportLine { readonly ordinal: number; readonly row: BillingRow; }
export interface BillingReportPageRequest { readonly report_id: string; readonly cursor?: string; readonly limit?: number; }
export interface BillingReportExpectation { readonly source_digest: string; readonly row_count: number; readonly ordinal: number; }
export interface BillingReportPage {
  readonly report: BillingReport;
  readonly rows: readonly BillingReportLine[];
  readonly next_cursor: string;
}
export interface BillingReportPageClient { billingReportPage(payload: BillingReportPageRequest, expected: BillingReportExpectation): Promise<BillingReportPage>; }
export interface BillingSourceView {
  readonly source: BillingSourceConfig;
  readonly state: string;
  readonly reason: string;
  readonly last_attempt_at: string | null;
  readonly report: BillingReport | null;
}
export interface BillingSummary {
  readonly as_of: string;
  readonly state: string;
  readonly reason: string;
  readonly sources: readonly BillingSourceView[];
}
