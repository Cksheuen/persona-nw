package persona.core.contracts

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.generated.ModelInheritanceCatalog
import persona.core.contracts.generated.ModelPurposeInheritance

class ModelInheritanceCatalogTest {
    private val fixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/catalogs.json").readText()
    ).jsonObject

    @Test fun legacyDecoderKeepsRowOrderAndTheEditableParents() {
        val old = JsonCodec.decodeFromJsonElement<ModelCatalog>(fixture.getValue("legacy"))
        val newer = JsonCodec.decodeFromJsonElement<ModelCatalog>(fixture.getValue("inheritance"))
        assertEquals(old.purposes, newer.purposes.take(old.purposes.size))
        assertEquals(
            listOf("assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate"),
            old.purposes.take(6).map { it.id },
        )
        val rows = old.purposes.associateBy { it.id }
        assertEquals("agent.new", rows.getValue("inbox.agent").parent)
        assertEquals("assistant", rows.getValue("lark.agent").parent)
        assertTrue(rows.getValue("lark.agent").supports("model"))
        assertEquals(1, old.purposes.count { it.id == "assistant.supervise" })
        val detail = JsonCodec.decodeFromJsonElement<ModelPurposeDetail>(fixture.getValue("detail")).purpose
        assertEquals("inbox.triage", detail.parent)
        assertEquals(emptyList<String>(), detail.fields)
    }

    @Test fun generatedResetReadsAndWritesAllThreeCompatibilityValues() {
        val view = fixture.getValue("inheritance").jsonObject
        val metadata = JsonCodec.decodeFromJsonElement<ModelInheritanceCatalog>(view)
        assertEquals(1, metadata.layoutVersion)
        assertEquals(11, metadata.counts.total)
        val rows = view.getValue("purposes").jsonArray.associateBy { it.jsonObject.getValue("id").jsonPrimitive.content }
        for ((id, compatible) in listOf("inbox.agent" to null, "meeting.room" to false, "translate" to true)) {
            val raw = rows.getValue(id).jsonObject.getValue("inheritance")
            val decoded = JsonCodec.decodeFromJsonElement<ModelPurposeInheritance>(raw)
            assertEquals(compatible, requireNotNull(decoded.reset).compatible)
            assertEquals(raw, Json.encodeToJsonElement(decoded))
        }
    }
}
