package persona.feature.agents

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.moduleapi.SecondaryAction.*
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.Session
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons

@Composable
internal fun AgentArchivesScreen(
    model: AgentArchivesState,
    machineNames: Map<String, String>,
    onBack: () -> Unit,
    onOpen: (Session) -> Unit,
) {
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.refresh() }
    var query by rememberSaveable { mutableStateOf("") }
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentHistory)
    var revealQuery by rememberSaveable { mutableStateOf(false) }
    val showFilter = placement.pinned(HistoryFilter) || placement.more(HistoryFilter) && revealQuery
    val effectiveQuery = if (showFilter) query else ""
    val rows = remember(state.sessions, effectiveQuery, machineNames) {
        val needle = effectiveQuery.trim()
        state.sessions.filter { session ->
            listOf(session.displayTitle, session.cwd, session.agentLabel, machineNames[session.machineId].orEmpty(),
                session.lastText.orEmpty()).any { it.contains(needle, ignoreCase = true) }
        }.sortedByDescending { it.updatedAt.orEmpty() }
    }
    JPage(stringResource(R.string.agents_archives_title), onBack = onBack, titleBusy = state.loading,
        actions = {
            val refreshLabel = stringResource(R.string.agents_archives_refresh)
            val canRefresh = !state.loading && state.busy == null
            if (placement.pinned(HistoryRefresh)) JIconButton(PersonaIcons.retry, refreshLabel, model::refresh, enabled = canRefresh)
            val more = placement.order(listOf(HistoryFilter, HistoryRefresh)).filter(placement::more).mapNotNull { action ->
                when (action) {
                    HistoryFilter -> JAction(stringResource(R.string.agents_archives_search), PersonaIcons.search, checked = revealQuery) {
                        revealQuery = !revealQuery
                    }
                    HistoryRefresh -> JAction(refreshLabel, PersonaIcons.retry, enabled = canRefresh, onClick = model::refresh)
                    else -> null
                }
            }
            AgentPlacementMore(more)
        }) { padding ->
        LazyColumn(Modifier.fillMaxSize().testTag("agent-archives"), contentPadding = padding) {
            if (showFilter) item("search") {
                JSearchField(query, { query = it }, stringResource(R.string.agents_archives_search),
                    Modifier.padding(horizontal = Tokens.Space.m))
            }
            item("description") {
                Text(stringResource(R.string.agents_archives_description),
                    Modifier.padding(Tokens.Space.m), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
            }
            state.error?.let { error -> item("error") {
                JInlineStatus(operationFeedback(error).text.resolve(agentResources()), Modifier.padding(Tokens.Space.m),
                    tone = InlineTone.Failed, action = {
                        JTextButton(stringResource(R.string.agents_archives_refresh), model::refresh,
                            enabled = !state.loading && state.busy == null)
                    })
            } }
            if (!state.loaded && state.loading) item("loading") { JLoading() }
            else if (state.loaded && rows.isEmpty()) item("empty") {
                JEmptyState(stringResource(if (effectiveQuery.isBlank()) R.string.agents_archives_empty else R.string.agents_archives_no_matches),
                    stringResource(R.string.agents_archives_empty_hint), icon = PhIcons.Archive)
            }
            items(rows, key = { it.key.path }) { session ->
                JRow(session.displayTitle, modifier = Modifier.padding(horizontal = Tokens.Space.m), subtitle = listOfNotNull(session.agentLabel,
                    machineNames[session.machineId] ?: session.machineId, session.cwd.takeIf { it.isNotBlank() }).joinToString(" · "),
                    onClick = { onOpen(session) }, trailing = {
                        val restoreLabel = stringResource(R.string.agents_archives_restore)
                        val canRestore = state.busy == null && !state.loading && model.api.supports(session.key)
                        val restore = { model.restore(session) }
                        if (placement.pinned(HistoryRestore) || state.busy == session.key) {
                            JButton(restoreLabel, restore, kind = JButtonKind.Quiet, size = JButtonSize.Small,
                                loading = state.busy == session.key, enabled = canRestore,
                                modifier = Modifier.testTag("restore:${session.key.path}"))
                        } else if (placement.more(HistoryRestore)) {
                            AgentPlacementMore(listOf(JAction(restoreLabel, enabled = canRestore, onClick = restore)))
                        }
                    })
            }
        }
    }
}
