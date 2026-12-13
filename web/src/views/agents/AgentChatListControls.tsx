// The Agents list's parts drawn only while the chat-list view or a filter is on (both off at first paint: the view is a
// choice off by default, the filters are not stored): the view's rows, the chips of what filters the list, and the
// filters' rules the list applies (lib/agent-chatlist-filter.ts). A chunk of their own, loaded on that need
// (AgentFilterEntry.tsx chatListParts), so the first screen carries none of them.
import { memo, useMemo, useState } from "react";
import { t } from "../../i18n";
import { flipPin } from "../../lib/agent-actions";
import {
  buildEvidenceSnippet,
  SEARCH_SCOPES,
  sessionHasError,
  type AgentDimensionFilters,
  type AgentFacetCounts,
  type EvalContext,
  type SearchPlan,
} from "../../lib/agent-chatlist-filter";
import { awaitsReply, justFinished, type AgentMutes } from "../../lib/agent-groups";
import { activityOf, backgroundWaiting, failureReason, sessionPreview, sessionTitle, stateOf, tabLabel } from "../../lib/format";
import { rowCards } from "../../lib/supervisor-held";
import { ownRow } from "../../lib/folded-rows";
import { openPaletteWith } from "../../lib/palette";
import { href, type Route } from "../../lib/router";
import { draftLine, rowLine } from "../../lib/row-line";
import { useLeftDraft } from "../../lib/drafts";
import { plainMarkdown } from "../../lib/plain-markdown";
import { rememberSessionRow, useStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { ultracodeMarkShown } from "../../lib/ultracode";
import { PHONE, useMedia } from "../../lib/viewport";
import { When } from "../../ui/When";
import { CodingAgentAvatar } from "../../ui/CodingAgentAvatar";
import { cx } from "../../ui/atoms";
import { contextMenuProps } from "../../ui/context-menu";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";
import { UltraMark } from "../chat/Ultracode";
import { CURRENT_ROW, type GoFn, type RegFn, type RowMenuFn, useRowMenuSource } from "../SidebarParts";
import { sidebarRowHover } from "../SidebarRowHover";
import { FACET_PAGES, resetOf } from "./agent-filter-shared";
import { AGENT_ROW_PIN, projectAgentRowMenu } from "./agent-row-menu-placements";
import { projectAgentsDirectory } from "./agents-directory-placements";

export { applyDimensionFilters, buildAgentFacets } from "../../lib/agent-chatlist-filter";

// What filters the list, above it and only while something does (#4397): each filter a chip with ×, the query ⌘K put on
// the list among them (its text opens ⌘K with it, to change it), then Reset; and with Search as Code on, its plan bar.
export function AgentFilterChips({
  filters,
  onChange,
  facets,
  plan,
}: {
  filters: AgentDimensionFilters;
  onChange: (next: AgentDimensionFilters) => void;
  facets: AgentFacetCounts;
  /** Search as Code's plan, for its bar: a list without it (the hub's paged list) shows none. */
  plan?: SearchPlan;
}) {
  const [editingPlan, setEditingPlan] = useState(false);
  const publicPlacements = usePublicUIPlacements();
  const formFactor = useMedia(PHONE) ? "compact" : "regular";
  const dirPlacements = useMemo(() => projectAgentsDirectory(publicPlacements, formFactor), [publicPlacements, formFactor]);
  const activeScope = SEARCH_SCOPES.find((s) => s.key === filters.scope) ?? SEARCH_SCOPES[0];

  const chips: { key: string; label: string; onRemove: () => void; onEdit?: () => void }[] = [];
  const query = filters.query.trim();
  if (query) {
    chips.push({
      key: "query",
      label: `${t("lib-agent-filter.query_chip")}: ${query}`,
      onRemove: () => onChange({ ...filters, query: "" }),
      onEdit: () => openPaletteWith(query),
    });
  }
  if (filters.scope !== "all") {
    chips.push({ key: "scope", label: `${t("lib-agent-filter.search_in")}: ${t(activeScope.labelKey)}`, onRemove: () => onChange({ ...filters, scope: "all" }) });
  }
  if (filters.pinnedOnly) {
    chips.push({ key: "pinned", label: t("lib-agent-filter.filter_pinned"), onRemove: () => onChange({ ...filters, pinnedOnly: false }) });
  }
  for (const f of FACET_PAGES) {
    for (const id of filters[f.key]) {
      const label = facets[f.key].find((x) => x.id === id)?.label ?? id;
      chips.push({
        key: `${f.key}:${id}`,
        label: `${t(f.labelKey)}: ${label}`,
        onRemove: () => onChange({ ...filters, [f.key]: filters[f.key].filter((x) => x !== id) }),
      });
    }
  }
  if (filters.since) {
    chips.push({ key: "since", label: `since:${filters.since}`, onRemove: () => onChange({ ...filters, since: undefined }) });
  }
  if (!dirPlacements.showFilters || (chips.length === 0 && !filters.searchAsCode)) return null;

  return (
    <div className="mt-1.5 flex flex-col gap-1.5 px-1" data-testid="agent-filter-chips">
      {chips.length > 0 && (
        <div className="flex flex-wrap items-center gap-1 text-[11px]" data-testid="scoped-filter-strip">
          {chips.map((chip) => (
            <span
              key={chip.key}
              data-chip={chip.key}
              className="inline-flex max-w-full items-center gap-1 rounded-full bg-inset py-0.5 pr-1 pl-2 font-medium text-ink shadow-hairline"
            >
              {chip.onEdit ? (
                /* ui-placement-ok: edits the active query chip inside projected filter strip */
                <button type="button" onClick={chip.onEdit} title={t("sidebar.search_sessions")} className="min-w-0 truncate text-left hover:text-accent-ink">
                  {chip.label}
                </button>
              ) : (
                <span className="min-w-0 truncate">{chip.label}</span>
              )}
              {/* ui-placement-ok: removes one active filter chip */}
              <button
                type="button"
                aria-label={t("lib-agent-filter.remove_filter", { name: chip.label })}
                onClick={chip.onRemove}
                className="flex size-4 shrink-0 items-center justify-center rounded-full text-ink-3 hover:bg-hover hover:text-ink"
              >
                <Icon name="x" size={9} stroke={2.4} />
              </button>
            </span>
          ))}
          {/* ui-placement-ok: resets active filter chips */}
          <button
            type="button"
            data-testid="scoped-filter-reset"
            onClick={() => onChange(resetOf(filters))}
            className="ml-auto shrink-0 whitespace-nowrap rounded-control px-1.5 py-0.5 font-medium text-accent-ink hover:bg-hover"
          >
            {t("lib-agent-filter.reset_filters")}
          </button>
        </div>
      )}

      {filters.searchAsCode && plan && (
        <div
          data-testid="search-as-code-plan"
          className="flex items-center gap-1.5 rounded-control bg-inset px-2 py-1 text-[11px] shadow-hairline ring-1 ring-accent/25"
        >
          <Icon name="code" size={12} stroke={2} className="shrink-0 text-accent-ink" />
          {editingPlan ? (
            <input
              autoFocus
              data-testid="search-as-code-input"
              aria-label={t("lib-agent-filter.search_plan")}
              value={filters.customPlanCode ?? plan.code}
              onChange={(e) => onChange({ ...filters, customPlanCode: e.target.value })}
              onBlur={() => setEditingPlan(false)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === "Escape") setEditingPlan(false);
              }}
              className="min-w-0 flex-1 bg-transparent font-mono text-ink outline-none"
            />
          ) : (
            /* ui-placement-ok: edits the search-as-code query plan */
            <button
              type="button"
              onClick={() => setEditingPlan(true)}
              title={`${t("lib-agent-filter.search_plan")}: ${plan.code}`}
              className="min-w-0 flex-1 truncate text-left font-mono text-ink hover:text-accent-ink"
            >
              {plan.code}
            </button>
          )}
          {/* ui-placement-ok: turns off search-as-code plan bar */}
          <button
            type="button"
            data-testid="search-as-code-off"
            aria-label={t("lib-agent-filter.search_as_code_off")}
            title={t("lib-agent-filter.search_as_code_off")}
            onClick={() => {
              setEditingPlan(false);
              onChange({ ...filters, searchAsCode: false, customPlanCode: undefined });
            }}
            className="flex size-4 shrink-0 items-center justify-center rounded-full text-ink-3 hover:bg-hover hover:text-ink"
          >
            <Icon name="x" size={9} stroke={2.4} />
          </button>
        </div>
      )}
    </div>
  );
}

/** The sentence behind the row's red error mark: the hub's failure reason first, then the turn/start/attention text the
 *  session carries; the generic error label when none is known. Used for the mark's title/accessible label and the card. */
function agentErrorReason(s: Session): string {
  return failureReason(s)?.trim()
    || s.turn_error?.trim()
    || s.start_error?.trim()
    || s.attention_reason?.trim()
    || t("sidebar-row-hover.error");
}

/** IM Chat-List style Agent Session Row, light variant:
 *  - One line at SessionRow rhythm: small coding-Agent mark + state dot, title (pin / Ultracode inline), tiny error mark, time
 *  - Search mode adds the role-attributed evidence snippet as a second line (the search result, not a resting detail)
 *  - Preview, stall hint and machine/project/tab/model/source/error details live in the hover card, which keyboard focus opens
 *  - Pin / more actions overlay the time on hover or focus without moving it (the time only goes invisible)
 */
export const AgentChatListRow = memo(function AgentChatListRow({
  s,
  k,
  reg,
  hover,
  active,
  to,
  go,
  pinned,
  mutes,
  filters,
  ctx,
  onMenu,
}: {
  s: Session;
  k: string;
  reg: RegFn;
  hover: (k: string | null) => void;
  active: boolean;
  to: Route;
  go: GoFn;
  pinned: boolean;
  mutes: AgentMutes;
  filters: AgentDimensionFilters;
  ctx: EvalContext;
  onMenu?: RowMenuFn;
}) {
  const { heldOnly, ix } = useStore((state) => rowCards(state.interactions, s.machine_id, s.session_id));
  const row = !s.view && heldOnly && stateOf(s) === "needs_you" ? { ...s, state: "working" as const, pending_interactions: 0 } : s;
  const st = activityOf(row);
  const title = sessionTitle(s);
  const awaiting = awaitsReply(row, mutes);
  const finished = justFinished(row, mutes);
  const draft = draftLine(useLeftDraft(`${s.machine_id}/${s.session_id}`));
  const touchLine: { lead?: string; text: string; tone?: "needs" | "reply" } | undefined = draft ?? rowLine(row, ix, awaiting, finished);
  const touchPreview = touchLine?.text || plainMarkdown(sessionPreview(s)) || s.activity?.trim() || "";
  const ultra = ultracodeMarkShown(s);
  const hasErr = sessionHasError(s, ctx.interactions);
  const showErrorMark = hasErr && st !== "needs_you";
  const errorReason = showErrorMark ? agentErrorReason(s) : "";

  const evidence = useMemo(
    () => (filters.query.trim() || filters.scope === "errors" ? buildEvidenceSnippet(s, filters.query, filters.scope, ctx) : null),
    [s, filters.query, filters.scope, ctx],
  );

  const hasTabAssociation = !!(s.slot_id?.trim() || s.tab_id?.trim());
  const associatedTab = hasTabAssociation ? tabLabel(s) : "";
  const regRow = useMemo(() => reg(k), [reg, k]);
  const readSource = useRowMenuSource(ownRow(s));
  const publicPlacements = usePublicUIPlacements();
  const formFactor = useMedia(PHONE) ? "compact" : "regular";
  const showPinButton = useMemo(
    () => projectAgentRowMenu(publicPlacements, formFactor).visibility[AGENT_ROW_PIN] !== "hidden",
    [publicPlacements, formFactor],
  );
  const rowHover = sidebarRowHover(() => ({
    title,
    session: row,
    draft,
    tab: associatedTab,
    agentList: true,
    error: showErrorMark,
    errorReason,
  }));
  const showMenu = !!onMenu;
  const actionCount = (showPinButton ? 1 : 0) + (showMenu ? 1 : 0);
  const hasActions = actionCount > 0;
  // The overlay is 24 px per button plus a 2 px gap; the cluster reserves the same width so hover covers only it.
  const clusterWidth = actionCount >= 2 ? "min-w-[56px]" : "min-w-[30px]";
  // On touch the overlay is always shown: reserve its width inside the link so the buttons sit beside the time.
  const touchTrailingPad = actionCount >= 2 ? "[@media(hover:none)]:pr-14" : "[@media(hover:none)]:pr-[30px]";

  return (
    <div
      data-testid="agent-chatlist-row"
      data-session-id={s.session_id}
      data-pinned={pinned ? "true" : "false"}
      className={cx(
        "group/row relative rounded-[10px] transition-colors",
        pinned && !active && "bg-inset/45 ring-1 ring-line/60",
      )}
    >
      <a
        ref={regRow}
        href={href(to)}
        onClick={(e) => {
          rememberSessionRow(s);
          go(to)(e);
        }}
        {...(onMenu ? contextMenuProps((at, el) => onMenu(s, el, at, readSource)) : {})}
        {...rowHover}
        onMouseEnter={() => hover(k)}
        onFocus={(e) => {
          hover(k);
          rowHover.onFocus(e);
        }}
        onBlur={(e) => {
          hover(null);
          rowHover.onBlur(e);
        }}
        aria-current={active ? "page" : undefined}
        className={cx(
          "sidebar-row relative z-10 flex w-full items-center gap-2 rounded-[10px] px-2.5 transition-colors",
          // touch: the always-visible pin/⋯ sit at the end, so reserve their width beside the time instead of covering it
          hasActions && touchTrailingPad,
          active ? CURRENT_ROW : "hover:bg-hover",
        )}
      >
        {/* Small coding-Agent mark with its state dot, matching SessionRow's thin list rhythm */}
        <CodingAgentAvatar session={row} size={16} markSize={15} ring="canvas" />
        <span className="flex size-3.5 shrink-0 items-center justify-center">
          <StatusMark state={stateOf(row)} awaiting={awaiting} finished={finished} waiting={backgroundWaiting(row)} />
        </span>

        {/* Title line; the evidence snippet is the only resting second line (search mode) */}
        <span className="flex min-w-0 flex-1 flex-col">
          {/* Line 1: Session title + Ultracode + pinned badge */}
          <span className="flex min-w-0 items-center gap-1.5">
            {pinned && (
              <span className="shrink-0 text-accent" title={t("sidebar.pinned")}>
                <Icon name="pin" size={11} stroke={2.3} />
              </span>
            )}
            <span
              className={cx(
                "min-w-0 flex-1 truncate text-[13px] leading-tight",
                active || st === "unread" || st === "needs_you" ? "font-semibold text-ink" : st === "offline" ? "text-ink-3" : "font-medium text-ink-2",
              )}
            >
              {title}
            </span>
            {ultra && <UltraMark size={10} />}
          </span>

          {/* Search mode only: the role-attributed evidence snippet is the one resting second line */}
          {evidence && (
            <span data-testid="agent-evidence-snippet" className="truncate text-[11.5px] leading-4 text-ink-2">
              <span
                className={cx(
                  "mr-1 font-semibold",
                  evidence.role === "error" ? "text-red" : evidence.role === "user" ? "text-accent-ink" : "text-ink-2",
                )}
              >
                {evidence.roleLabel}
              </span>
              <span>{evidence.before}</span>
              {evidence.match && (
                <mark className="rounded-[3px] bg-accent-tint px-0.5 font-medium text-accent-ink">
                  {evidence.match}
                </mark>
              )}
              <span>{evidence.after}</span>
            </span>
          )}

          {/* Touch only: the hover card never opens on a touch screen, so the old status/preview line stays as this
              second line there; hover-capable devices keep the row to one line and read it in the card. */}
          {!evidence && touchPreview && (
            <span data-testid="agent-touch-preview-line" className="hidden truncate text-submeta leading-4 text-ink-3 [@media(hover:none)]:block">
              {touchLine?.lead && (
                <span className={cx("mr-1 font-medium", touchLine.tone === "reply" ? "text-green" : "text-status-needs-ink")}>
                  {touchLine.lead}
                </span>
              )}
              {touchPreview}
            </span>
          )}
        </span>

        {/* The trailing status/time cluster stays in flow; the actions overlay covers it on hover/focus. Its min width
            matches the overlay so the overlay covers only this cluster, never the title tail. On touch it stays visible:
            the link's touch padding places the always-shown buttons beside it. */}
        <span
          className={cx(
            "flex shrink-0 items-center justify-end gap-1.5",
            hasActions && clusterWidth,
            hasActions && "group-hover/row:invisible group-focus-within/row:invisible",
          )}
        >
          {showErrorMark && (
            <span className="inline-flex items-center" title={errorReason}>
              <Icon name="warning" size={12} stroke={2.2} className="text-red" />
              <span className="sr-only">{errorReason}</span>
            </span>
          )}
          <When at={s.updated_at} className="shrink-0 whitespace-nowrap text-[11px] text-ink-3" />
        </span>
      </a>

      {/* Hover / keyboard actions: One-click Pin/Unpin + More. Absolute and vertically centered so the one-line row never
          changes height; the trailing cluster is only made invisible above, never removed from flow. */}
      {hasActions && (
        <div className="absolute top-1/2 right-1.5 z-20 hidden -translate-y-1/2 items-center gap-0.5 group-hover/row:flex group-focus-within/row:flex [@media(hover:none)]:flex">
          {showPinButton && (
            /* ui-placement-ok: projected core/agents.row-pin quick action */
            <button
              type="button"
              data-testid="agent-row-pin-button"
              aria-label={pinned ? t("sidebar.unpin") : t("sidebar.pin")}
              title={pinned ? t("sidebar.unpin") : t("sidebar.pin")}
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                void flipPin(s);
              }}
              className={cx(
                "flex size-6 items-center justify-center rounded-[6px] bg-hover transition-colors hover:bg-hover-2",
                pinned ? "text-accent" : "text-ink-3 hover:text-ink",
              )}
            >
              <Icon name="pin" size={12} stroke={2.1} />
            </button>
          )}
          {onMenu && (
            /* ui-placement-ok: host-protected row overflow trigger */
            <button
              type="button"
              aria-label={t("sidebar.agent_actions")}
              aria-haspopup="menu"
              title={t("sidebar.more")}
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                onMenu(s, e.currentTarget.parentElement ?? e.currentTarget, undefined, readSource);
              }}
              className="flex size-6 items-center justify-center rounded-[6px] bg-hover text-ink-3 hover:bg-hover-2 hover:text-ink"
            >
              <Icon name="more" size={13} />
            </button>
          )}
        </div>
      )}
    </div>
  );
});
