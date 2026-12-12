package persona.core.moduleapi

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementAdoptRecommendation
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementID
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementLeaf
import persona.core.contracts.generated.UIPlacementMoveBefore
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRevision
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned

class SecondaryPlacementTest {
    // Android-specific defaults in the Hub's Phase 6-0 recommendation.
    private val defaults = listOf(
        "inbox.list-toolbar" to "filters search source-scopes selection-actions",
        "inbox.detail-toolbar" to "hand-off detail-status reply-quote",
        "tasks.board-toolbar" to "board-find open-detail",
        "tasks.detail-toolbar" to "done-check | quiet delete",
        "agents.directory-actions" to """
            directory-filters directory-grouping directory-new-agent directory-new-in-group |
            directory-search directory-sort directory-style directory-terminal-history directory-group-actions
        """,
        "agents.row-menu" to """
            | row-seen row-attach row-pin row-rename row-mute row-hand-off row-link-todo row-unlink-todo
            row-copy-folder row-copy-resume row-archive row-close row-delete
        """,
        "agents.worktree-actions" to "| worktree-new-child worktree-rename worktree-copy-name worktree-copy-path worktree-delete",
        "agents.history-actions" to "history-filter history-resume history-refresh history-restore | history-compare-runs",
        "agents.workspace-board-toolbar" to "board-select | board-move board-pin board-rename board-reorder",
        "terminal.history-and-pane-actions" to "new settings | wrap",
        "files.preview-toolbar" to "| view-mode preview-reload",
        "files.browser-toolbar" to "| hidden-files download rename move copy-path delete",
        "files.workspace-tabs" to "workspace-browser workspace-git git-refresh git-history",
        "web-and-document-preview.toolbar" to "| copy-link open-tab",
    )

    private val host = UIPlacementBinding(hosts = listOf("web", "android"))
    private val catalog = SecondaryPlacementRegion.entries.map { region ->
        val (name, words) = defaults.single { (name, _) -> region.region.id.raw == "core/$name" }
        UIPlacementBucket(UIPlacementScope("global"), region.region.id, entries = buildList {
            words.split('|').forEachIndexed { bucket, actions ->
                actions.trim().split(Regex("\\s+")).filter(String::isNotEmpty).forEach { action ->
                    add(UIPlacementEntry(UIPlacementID("core/${name.substringBefore('.')}.$action"), host,
                        if (bucket == 0) Pinned else More))
                }
            }
        })
    }

    private fun snapshot(
        baseline: List<UIPlacementBucket> = catalog,
        overrides: List<UIPlacementBucket> = emptyList(),
    ) = UIPlacementSnapshot(
        UIPlacementLayout(revision = UIPlacementRevision("preview"), baseline = baseline, overrides = overrides),
        UIPlacementRecommendation("recommendation", catalog),
    )

    @Test fun everyRegionKeepsNativeChoicesWithAndWithoutAnAcceptedRecommendation() {
        assertEquals(defaults.size, SecondaryPlacementRegion.entries.size)
        for ((surface, bucket) in SecondaryPlacementRegion.entries.zip(catalog)) {
            val expected = bucket.entries.orEmpty().associate { it.id to it.visibility }
            assertEquals(expected.keys, surface.region.entries)
            for (form in UIPlacementFormFactor.entries) {
                for (input in listOf(null, snapshot(baseline = emptyList()), snapshot())) {
                    val layout = SecondaryPlacement(input, form, surface)
                    assertEquals(surface.region.id.raw, expected, surface.actions.associate { it.id to layout.choice(it) })
                    assertEquals(surface.actions, layout.order(surface.actions))
                }
            }
        }
    }

    @Test fun everyRegionFiltersAndReordersOnlyItsNativeActionsAndOnlyInTheEditedWindow() {
        for (surface in SecondaryPlacementRegion.entries) {
            val (first, second) = surface.actions
            val native = listOf(first to "first", null to "back or retry", second to "second", second to "another contextual choice")
            val override = UIPlacementBucket(UIPlacementFormFactor.Compact.clientScope, surface.region.id,
                entries = listOf(UIPlacementEntry(first.id, visibility = More), UIPlacementEntry(second.id, visibility = Pinned)),
                order = listOf(second.id, first.id))
            val configured = snapshot(overrides = listOf(override))
            val compact = SecondaryPlacement(configured, UIPlacementFormFactor.Compact, surface)
            assertTrue(compact.more(first))
            assertTrue(compact.pinned(second))
            assertEquals(listOf("second", "back or retry", "another contextual choice", "first"), compact.menu(native))
            val regular = SecondaryPlacement(configured, UIPlacementFormFactor.Regular, surface)
            assertEquals(native.map { it.second }, regular.menu(native))
            val hidden = SecondaryPlacement(snapshot(overrides = listOf(override.copy(entries = surface.actions.map {
                UIPlacementEntry(it.id, visibility = Hidden)
            }))), UIPlacementFormFactor.Compact, surface)
            assertFalse(hidden.shown(first))
            assertEquals(listOf("back or retry"), hidden.menu(native))
            assertTrue(hidden.menu(native.filter { it.first != null }).isEmpty())
        }
    }

    @Test fun anUnavailableOrOlderHubUsesTheNativeControlsEvenWithCachedPreferences() {
        val surface = SecondaryPlacementRegion.TaskDetail
        val action = SecondaryAction.TaskDoneCheck
        val form = UIPlacementFormFactor.Compact
        val snapshot = snapshot(overrides = listOf(UIPlacementBucket(form.clientScope, surface.region.id,
            entries = listOf(UIPlacementEntry(action.id, visibility = Hidden)))))
        for (access in listOf(UIPlacementAccess.Unsupported, UIPlacementAccess.Unavailable, UIPlacementAccess.ReadOnly)) {
            val source = UIPlacementEditorState(snapshot, access)
            assertNull(source.secondaryPlacementSnapshot())
            assertTrue(SecondaryPlacement(source.secondaryPlacementSnapshot(), form, surface).pinned(action))
        }
    }

    @Test fun firstMoveAcceptsNativePeerDefaultsInTheSameScopedTransaction() {
        val surface = SecondaryPlacementRegion.TaskDetail
        val (done, quiet, delete) = surface.actions
        // An owner who started on an older Web Hub has a different inherited bucket for the done check.
        val legacy = catalog.filter { it.regionId == surface.region.id }.map { bucket ->
            bucket.copy(entries = bucket.entries.orEmpty().map {
                it.copy(binding = UIPlacementBinding(hosts = listOf("web")), visibility = More)
            })
        }
        val preview = snapshot(baseline = legacy)
        val patch = requireNotNull(preview.moveBefore(surface.region, UIPlacementFormFactor.Regular, delete.id, done.id,
            listOf(done.id, quiet.id, delete.id))).patch(preview)
        val adopt = patch.operations.first() as UIPlacementAdoptRecommendation
        assertEquals(preview.layout.revision, adopt.revision)
        assertEquals(preview.recommendation.digest, adopt.recommendationDigest)
        assertEquals(setOf(done.id, quiet.id, delete.id), adopt.confirmed.map { it.target.id }.toSet())
        assertEquals(listOf(done.id), adopt.confirmed.filter { it.leaf == UIPlacementLeaf.Visibility }.map { it.target.id })
        assertTrue(adopt.confirmed.all { it.target.scope == UIPlacementScope("android:regular") })
        val moves = patch.operations.drop(1).map { it as UIPlacementMoveBefore }
        assertEquals(listOf(done.id to quiet.id, delete.id to done.id), moves.map { it.target.id to it.beforeId })

        val edit = requireNotNull(preview.visibilityTarget(surface.region, UIPlacementFormFactor.Compact, done.id)).change(Hidden)
        val firstEdit = edit.patch(preview).operations.first() as UIPlacementAdoptRecommendation
        assertEquals(listOf(UIPlacementLeaf.Binding, UIPlacementLeaf.Visibility), firstEdit.confirmed.map { it.leaf })
    }
}
