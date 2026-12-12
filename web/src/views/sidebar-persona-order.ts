// The sidebar's Persona chats, top to bottom, as one function (#28723): the pinned chats (常驻), the tag groups, 等你回复
// and Recent, and the chats past Recent's count that only All chats lists. Sidebar.tsx draws its block from it, and
// Forward to (lib/forward-targets.ts) lists Persona's chats from it, so the two keep one order when the sidebar changes.
// No DOM, no hooks: what it reads (the count, the mutes, the tags just written) comes in as arguments.
import { t } from "../i18n";
import { awaitsReply, type AgentMutes } from "../lib/agent-groups";
import { isBackgroundSupervisor } from "../lib/background-supervisor";
import { conversationGroups, groupConversations, withPendingTags, type ConversationTagGroup } from "../lib/conversation-groups";
import { recentConversations } from "../lib/conversation-origins";
import { directionExternal } from "../lib/direction-names";
import { activityOf } from "../lib/format";
import type { TargetGroup } from "../lib/forward-targets";
import { ALWAYS_SHOWN_CAP, planRecent, type AlwaysKind, type RecentPlan } from "../lib/sidebar-recent";
import type { AssistantInfo, ConversationGroup, Session } from "../lib/types";
import { resolveSidebarDirections, type SidebarDirectionEntry } from "./SidebarDirections";
import { unreadShown } from "./SidebarRows";
import {
  DEFAULT_SIDEBAR_CONVERSATIONS,
  NAV_CONVERSATION_PINNED_SECTION,
  NAV_CONVERSATION_RECENT_SECTION,
  NAV_CONVERSATION_TAG_GROUPS,
  NAV_CONVERSATION_WAITING_SECTION,
  type ProjectedSidebarConversations,
} from "./sidebar-placements";

// Recent's chats that take none of its count's places (#28535), by kind: 等你回复, a question or an approval waiting on
// you (Needs you) or a reply that asked you something you have not answered (Awaiting your reply), which is what needs a
// hand and so gets a subgroup of its own above Recent; one at work (its row's arc); one holding a reply nobody has read
// (its row's Unread dot). Just finished's plain dot stays an ordinary chat. The rows are the store's, which the seen
// outbox already holds seen (lib/store.ts).
export const alwaysKind = (c: Session, mutes: AgentMutes, treeRunning = false): AlwaysKind | undefined => {
  const st = activityOf(c);
  if (st === "needs_you" || awaitsReply(c, mutes)) return "waiting";
  if (st === "working" || treeRunning) return "running";
  if (unreadShown(c)) return "unread";
};

const NO_SESSIONS: Session[] = [];
export const NO_PLAN: RecentPlan<Session> = { waiting: NO_SESSIONS, recent: NO_SESSIONS, folded: { waiting: 0, running: 0, unread: 0 }, foldAt: null };

/** The leaders the sidebar lists as 常驻 (#4331): never the main chat or the built-in background supervisor. */
export function sidebarLeaders(assistant: Pick<AssistantInfo, "leaders" | "main" | "background_supervisor"> | null | undefined): string[] {
  return (assistant?.leaders ?? []).filter((id) => id !== assistant?.main && !isBackgroundSupervisor(assistant, id));
}

export interface PersonaChatOrder {
  /** 常驻, in the hub's order; an external one stands for an Agent and has no conversation. */
  directions: SidebarDirectionEntry[];
  /** The user's other chats, in their order (Recent's list before its count): a press and hold moves them in it. */
  own: Session[];
  /** `own` with the tags just written drawn in. */
  chats: readonly Session[];
  groupList: ConversationGroup[];
  /** The pinned tag groups, each with its chats. */
  tagGroups: ConversationTagGroup<Session>[];
  /** The chats in no tag group: 等你回复's, Recent's and the ones past its count. */
  ungrouped: Session[];
  plan: RecentPlan<Session>;
  /** The chats the block does not show (past Recent's count, past the cap while it is folded), in the list's order. */
  rest: Session[];
}

export type PersonaChatSectionVisibility = Pick<
  ProjectedSidebarConversations,
  "showPinnedSection" | "showTagGroups" | "showWaitingSection" | "showRecentSection"
>;

export type PersonaChatSectionPlacement = PersonaChatSectionVisibility & Pick<ProjectedSidebarConversations, "sectionOrder">;

/** The Persona chats block. `conversations`: the sidebar's (SidebarDirections.tsx sidebarConversations); `pendingTags`:
 *  the tags this page just wrote (lib/conversation-groups.ts); `recentCount`: Recent's count with its Show more's;
 *  `alwaysOpen`: the cap's fold opened; `codeProjects`: the chats are under their projects in the Agents block. */
export function personaChatOrder(o: {
  assistant: AssistantInfo | null | undefined;
  conversations: readonly Session[];
  pendingTags: ReadonlyMap<string, string[]>;
  recentCount: number;
  mutes: AgentMutes;
  alwaysOpen?: boolean;
  codeProjects?: boolean;
  treeRunningIds?: ReadonlySet<string>;
  sections?: PersonaChatSectionVisibility;
  /** While the sidebar holds the block still (use-held-persona-chats.ts): each chat's time and kind as of the hold. */
  timeOf?: (c: Session) => string | undefined;
  kindOf?: (c: Session) => AlwaysKind | undefined;
}): PersonaChatOrder {
  const a = o.assistant;
  const showTagGroups = o.sections?.showTagGroups ?? true;
  const showWaiting = o.sections?.showWaitingSection ?? true;
  const leaders = sidebarLeaders(a);
  const directions = resolveSidebarDirections({
    leaders,
    main: a?.main,
    backgroundSupervisor: a?.background_supervisor,
    conversations: o.conversations,
    externalOf: directionExternal,
  });
  const own = recentConversations(o.conversations, a?.main, leaders, a?.background_supervisor, a?.recent_task_chats === true, a?.conversation_order, o.timeOf);
  const chats = withPendingTags(own, o.pendingTags);
  const groupList = conversationGroups(a);
  const { groups: tagGroups, ungrouped } = showTagGroups ? groupConversations(chats, groupList) : { groups: [], ungrouped: [...chats] };
  const kindOf = o.kindOf ?? ((c: Session) => alwaysKind(c, o.mutes, o.treeRunningIds?.has(c.session_id)));
  const plan = o.codeProjects ? NO_PLAN : planRecent(ungrouped, o.recentCount, ALWAYS_SHOWN_CAP, kindOf, o.alwaysOpen ?? false, showWaiting);
  const shown = new Set([...plan.waiting, ...plan.recent]);
  return {
    directions,
    own,
    chats,
    groupList,
    tagGroups,
    ungrouped,
    plan,
    rest: ungrouped.filter((c) => !shown.has(c)),
  };
}

/** Forward to's Persona groups (lib/forward-targets.ts): the block's, top to bottom, under the sidebar's own headings
 *  (Recent's only where the sidebar gives it one), honoring `core/navigation.sidebar-conversations` section order and
 *  visibility; and the chats it does not show. A direction outside Persona is an Agent's and is listed with the Agents. */
export function personaTargetGroups(
  order: PersonaChatOrder,
  placement: PersonaChatSectionPlacement = DEFAULT_SIDEBAR_CONVERSATIONS,
): { groups: TargetGroup[]; rest: Session[] } {
  const groups: TargetGroup[] = [];
  const hiddenChats: Session[] = [];
  const hasVisibleSubgroups =
    (placement.showPinnedSection && order.directions.length > 0) ||
    (placement.showTagGroups && order.tagGroups.length > 0) ||
    (placement.showWaitingSection && order.plan.waiting.length > 0);

  for (const sectionId of placement.sectionOrder) {
    if (sectionId === NAV_CONVERSATION_PINNED_SECTION) {
      const directionSessions = order.directions.flatMap((d) => d.conversation ?? []);
      if (placement.showPinnedSection) {
        groups.push({ id: "directions", title: t("sidebar.directions"), sessions: directionSessions });
      } else {
        hiddenChats.push(...directionSessions);
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_TAG_GROUPS) {
      if (placement.showTagGroups) {
        for (const g of order.tagGroups) {
          groups.push({ id: `tag:${g.tag}`, title: g.tag, sessions: g.items });
        }
      } else {
        for (const g of order.tagGroups) hiddenChats.push(...g.items);
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_WAITING_SECTION) {
      if (placement.showWaitingSection) {
        groups.push({ id: "waiting", title: t("sidebar.waiting_chats"), sessions: order.plan.waiting });
      } else {
        hiddenChats.push(...order.plan.waiting);
      }
      continue;
    }
    if (sectionId === NAV_CONVERSATION_RECENT_SECTION) {
      if (placement.showRecentSection) {
        groups.push({ id: "recent", title: hasVisibleSubgroups ? t("sidebar.recent_chats") : "", sessions: order.plan.recent });
      } else {
        hiddenChats.push(...order.plan.recent);
      }
    }
  }

  return {
    groups,
    rest: hiddenChats.length > 0 ? [...hiddenChats, ...order.rest] : order.rest,
  };
}
