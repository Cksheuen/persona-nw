// Lazy-loaded display-options checklist menu for the Web sidebar's conversation rows (#27527).
// Loaded on hover/focus/click from SidebarDisplayControls so menu copy and rendering stay off the first screen.
import { t } from "../i18n";
import {
  isDefaultRowDisplay,
  resetSidebarRowDisplay,
  restoreSidebarRowDisplay,
  toggleSidebarRowDisplayOption,
  useSidebarRowDisplay,
} from "../lib/sidebar-display";
import { Menu, toast, type MenuItem } from "../ui/atoms";
import { DEFAULT_SIDEBAR_CONVERSATIONS, effectiveSidebarRowDisplay, type ProjectedSidebarConversations } from "./sidebar-placements";

export function SidebarRowDisplayMenu({
  anchor,
  onClose,
  convPlacement = DEFAULT_SIDEBAR_CONVERSATIONS,
}: {
  anchor: HTMLElement;
  onClose: () => void;
  convPlacement?: ProjectedSidebarConversations;
}) {
  const prefs = useSidebarRowDisplay();
  const effective = effectiveSidebarRowDisplay(prefs, convPlacement);
  const isDefault = isDefaultRowDisplay(prefs);
  const reset = () => {
    const before = resetSidebarRowDisplay();
    toast(t("sidebar-display.row_reset_done"), "info", {
      label: t("sidebar-display.undo"),
      run: () => restoreSidebarRowDisplay(before),
    });
  };
  const items: MenuItem[] = [
    {
      key: "machineBadge",
      label: t("sidebar-display.machine_badge"),
      icon: "machine",
      checkbox: true,
      checked: effective.machineBadge,
      disabled: !convPlacement.showRowMachine,
      keepOpen: true,
      onSelect: () => toggleSidebarRowDisplayOption("machineBadge"),
    },
    {
      key: "originMark",
      label: t("sidebar-display.origin_mark"),
      icon: "fork",
      checkbox: true,
      checked: effective.originMark,
      disabled: !convPlacement.showRowOrigin,
      keepOpen: true,
      onSelect: () => toggleSidebarRowDisplayOption("originMark"),
    },
    {
      key: "timestamp",
      label: t("sidebar-display.timestamp"),
      icon: "clock",
      checkbox: true,
      checked: effective.timestamp,
      disabled: !convPlacement.showRowTimestamp,
      keepOpen: true,
      onSelect: () => toggleSidebarRowDisplayOption("timestamp"),
    },
    {
      key: "secondaryHints",
      label: t("sidebar-display.secondary_hints"),
      icon: "info",
      checkbox: true,
      checked: effective.secondaryHints,
      disabled: !convPlacement.showRowSecondaryHints,
      keepOpen: true,
      onSelect: () => toggleSidebarRowDisplayOption("secondaryHints"),
    },
    {
      key: "reset",
      label: t("sidebar-display.reset"),
      icon: "undo",
      divider: true,
      disabled: isDefault,
      onSelect: reset,
    },
  ];
  return (
    <Menu
      anchor={anchor}
      onClose={onClose}
      align="right"
      width={240}
      header={t("sidebar-display.row_header")}
      items={items}
    />
  );
}
