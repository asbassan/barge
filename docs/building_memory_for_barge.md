# Building a Memory Layer for Barge

A design document capturing the architecture decisions, research foundations, and implementation
approach for adding long-term memory to an agent operating on the Barge codebase.

---

## 1. The Problem

Without memory, an agent resolving bugs in Barge is stateless — it has no knowledge of the
codebase conventions, past bug resolutions, or architectural patterns. Every session starts
from zero. The goal is to build a memory layer that allows the agent to:

- Learn code conventions, architecture, and patterns on first exposure
- Accumulate bug resolution experiences over time
- Retrieve relevant past knowledge when encountering new bugs
- Give the developer full control over what gets stored and retrieved

---

## 2. Instruction-Driven Memory vs Coded Memory Harness

### Current Approach (Instruction-Driven)

The agent is given directives to write learned information to `.md` files. On next invocation,
those files are loaded into context and the agent proceeds.

```
Developer instructs → LLM writes .md files → next session loads files → LLM reads and proceeds
```

**Limitations:**
- The LLM decides what to write — reliability depends on LLM compliance
- All files are loaded into context on every invocation — context grows unboundedly
- No semantic search — LLM reads everything linearly
- Breaks down at scale (100+ memories)
- Not part of the agent runtime — a side channel

### Coded Memory Harness

Memory management is handled by the framework, not the LLM.

```
Runner → SessionService (auto-captures events) → MemoryService (structured store) → semantic retrieval
```

**Advantages:**
- Framework guarantees memory lifecycle — not LLM judgment
- Only relevant memories are retrieved — context stays fixed size
- Vector similarity enables semantic matching at scale
- Developer has full programmatic control over what gets stored
- Memory is auditable, inspectable, and editable

---

## 3. Memory Types (From Chapter 8 — Agentic Design Patterns)

Based on Chapter 8: Memory Management of *Agentic Design Patterns* (Gulli), agent memory
is categorized as follows:

### Short-Term Memory (Session / State)

- Lives within the LLM context window for the duration of one conversation
- Managed via `SessionService` in Google ADK
- `session.state` — key-value scratchpad for the active chat
- `session.events` — append-only transcript of the conversation
- Lost when the session ends

**State key prefixes (ADK):**

| Prefix | Scope |
|--------|-------|
| *(none)* | Current session only |
| `user:` | Persists across sessions for a user |
| `app:` | Shared across all users |
| `temp:` | Current processing turn only |

### Long-Term Memory (MemoryService)

- Persists across sessions in external storage
- Managed via `MemoryService` (`add_session_to_memory`, `search_memory`)
- Retrieved via semantic similarity search
- Three subtypes (from cognitive science):

| Type | Description | Barge Example |
|------|-------------|---------------|
| Semantic | Facts and concepts | Code conventions, module architecture |
| Episodic | Past events and experiences | Past bug resolutions |
| Procedural | Behavioral rules | Agent's system prompt, updated via reflection |

---

## 4. The Full Stack for Barge

### Framework and Model

| Component | Choice | Reason |
|-----------|--------|--------|
| Orchestration | LangGraph | Stateful graph, LLM-agnostic, first-class long-term memory |
| LLM | DeepSeek V3 / R2 | Open source, LangChain integration available |
| Short-term storage | SQLite checkpointer | Local, no external services, resumable sessions |
| Long-term storage | SQLite + embeddings | Full control, portable, single file |
| Embedding model | CodeBERT / nomic-embed-code | Code-aware semantic similarity |

### Why LangGraph Over ADK

LangGraph is LLM-agnostic — swapping DeepSeek for another model requires no changes to the
memory infrastructure. Google ADK is more tightly coupled to the Gemini ecosystem and Vertex AI
backends.

### Toggleable Long-Term Memory

Long-term memory retrieval is controlled by a flag in the graph state:

```python
if state["memory_enabled"]:
    memories = store.search(
        namespace=("barge", "bugs"),
        query=current_bug_description,
        limit=5
    )
    # inject into agent context
```

Default: on. Can be toggled per session or per user.

---

## 5. Final Memory Architecture

### Storage

```
SQLite database
├── memories table
│   ├── id          INTEGER PRIMARY KEY
│   ├── category    TEXT        -- 'bug', 'convention', 'architecture'
│   ├── content     TEXT        -- full readable text
│   └── embedding   BLOB        -- vector for similarity search
└── checkpoints table           -- LangGraph short-term state
```

### Write Flow

```
Bug #1 resolved
      ↓
Developer (or approved agent action) decides what to store
      ↓
store.put(("barge", "bugs"), "bug_001", {
    "problem":       "null pointer in auth middleware",
    "root_cause":    "session not initialized before middleware runs",
    "solution":      "...",
    "files_changed": ["src/middleware/auth.js"],
    "pattern":       "initialization_order"
})
      ↓
Embedding model converts content → vector
      ↓
Text + vector stored in SQLite
```

Developer controls the trigger — memory is only written after explicit approval, not
automatically by the LLM. This prevents bad resolutions from polluting future retrievals.

### Read / Retrieval Flow

```
New bug: "undefined variable in session handler"
      ↓
Step 1: Embedding model converts query → vector
        (fast, no LLM call, runs locally)
      ↓
Step 2: Cosine similarity against stored embeddings
        "undefined variable" ≈ "null pointer exception"
        similarity score: 0.94  (learned from model training, not explicit reasoning)
      ↓
Step 3: Top-10 candidates retrieved from SQLite (text)
      ↓
Step 4: LLM reranker picks top-3 most relevant
        (LLM reasoning applied only to small candidate set — cheap)
      ↓
Step 5: Top-3 memories injected into agent context
      ↓
Agent resolves bug with accumulated knowledge
```

### Why Hybrid (Embedding + LLM Reranker)

| Layer | Role | Speed | Cost |
|-------|------|-------|------|
| Embedding similarity | Broad semantic retrieval (top-10) | Fast | Cheap — no LLM call |
| LLM reranker | Precise relevance ranking (top-3) | Slow | Applied to small set only |

The embedding model narrows the search space. The LLM applies reasoning only where it matters.

### Context Efficiency

| | Instruction-driven .md | Coded memory harness |
|---|---|---|
| Context per invocation | All memories loaded | Top-3 retrieved only |
| Grows with memory size | Yes — unbounded | No — fixed retrieval window |
| Token cost at bug #200 | Much higher than bug #1 | Same as bug #1 |

---

## 6. The "Teaching" Workflow for Barge

### Phase 1: Onboarding (One-time)

Store structured knowledge about the Barge codebase:

```python
# Code conventions
store.put(("barge", "conventions"), "naming", {
    "content": "snake_case for functions, PascalCase for classes, ..."
})

# Architecture
store.put(("barge", "architecture"), "modules", {
    "content": "controllers in /src/controllers, middleware in /src/middleware, ..."
})
```

### Phase 2: Bug Resolution Loop

```
Bug #N arrives
      ↓
Agent retrieves relevant conventions + similar past bugs
      ↓
Agent proposes resolution
      ↓
Developer approves
      ↓
Resolution stored as episodic memory
      ↓
Pattern generalized → stored as semantic memory (if applicable)
```

Over time the agent becomes increasingly capable on Barge-specific patterns without any
model fine-tuning. Knowledge is live — update the store, agent knows immediately. No retraining.

---

## 7. Recommended Embedding Models

| Model | Size | Best for |
|-------|------|---------|
| `all-MiniLM-L6-v2` | 80MB | General text, fast baseline |
| `nomic-embed-text` | 270MB | Better semantic understanding |
| `microsoft/codebert-base` | 500MB | Code + text mixed — ideal for Barge |
| `nomic-embed-code` | 270MB | Code-specific, strong on bug patterns |

`CodeBERT` or `nomic-embed-code` is recommended — they capture code-specific semantics so
"null pointer", "undefined variable", "NoneType has no attribute", and "cannot read property
of undefined" cluster correctly across languages.

---

## 8. Open Source Projects Using This Architecture

| Project | Match | Notes |
|---------|-------|-------|
| **Mem0** (`mem0ai/mem0`) | Text storage + embedding retrieval + categorization | Most complete, drop-in memory API, swappable backends |
| **Letta / MemGPT** (`cpacker/MemGPT`) | Text archival storage + embedding search + tiered memory | See research paper below |
| **Microsoft Semantic Kernel** | SQLite + embedding model front layer | Enterprise-grade, well documented |
| **LlamaIndex Memory Modules** | Chat store + embedding retriever | Well documented with code examples |
| **Cognee** (`topoteretes/cognee`) | Knowledge graph + vector search hybrid | Graph + vector combined |
| **ChromaDB** | Text + embedding storage + similarity search | What this architecture builds, as a library |

---

## 9. Research Papers

### MemGPT: Towards LLMs as Operating Systems
**Authors:** Packer, Wooders, Lin, Fang, Patil, Stoica, Gonzalez
**Institution:** UC Berkeley, 2023

The closest single paper to this architecture. Core analogy: LLM memory works like OS virtual memory.

```
Context Window  =  RAM    (fast, limited, in-context)
External Storage = Disk   (slow, unlimited, out-of-context)
LLM             =  OS     (manages paging between the two)
```

Memory is stored as raw text in archival storage. Embedding similarity search retrieves
relevant entries at query time. The LLM has explicit function calls:

```python
archival_memory_insert(content)   # write to long-term storage
archival_memory_search(query)     # embedding similarity search
conversation_search(query)        # search past conversations
```

**Key difference from Barge architecture:** In MemGPT, the LLM decides what to store via
function calls. In Barge, the developer controls writes — giving full auditability over what
the agent learns.

---

### Generative Agents: Interactive Simulacra of Human Behavior
**Authors:** Park, O'Brien, Cai, Morris, Liang, Bernstein
**Institution:** Stanford University, 2023

Closest match for the text-storage + embedding-retrieval + categorization pattern.

- Memory stream stores all observations as raw text
- Retrieval score = recency + importance + relevance (embedding cosine similarity)
- Categories: Observations → Reflections → Plans
- Agent builds memory stream across interactions

The retrieval mechanism — embedding similarity over a text store — is exactly the pattern
used in this architecture.

**Key difference:** Designed for social simulation agents, not code tasks. Developer does not
control writes — the agent generates its own memories.

---

### Voyager: An Open-Ended Embodied Agent with Large Language Models
**Authors:** Wang, Xie, Jiang, Mandlekar, Xiao, Zhu, Fan, Anandkumar
**Institution:** NVIDIA, 2023

Most relevant for the code-specific use case.

- Maintains a skill library of reusable code/text stored as plain text
- Embedding similarity retrieves relevant skills for new tasks
- Agent accumulates skills across episodes — directly analogous to Barge accumulating
  bug resolution patterns

**Key difference:** Designed for Minecraft task completion. Skill library maps directly
to Barge's memory store of bug resolutions and code conventions.

---

### Cognitive Architectures for Language Agents (CoALA)
**Authors:** Sumers, Yao, Narasimhan, Griffiths
**Institution:** Princeton / Stanford, 2023

The definitive academic framework formalizing the memory taxonomy used in this architecture.

Formally defines:
- **Semantic memory** — facts and concepts (code conventions, module architecture)
- **Episodic memory** — past events (bug resolutions)
- **Procedural memory** — behavioral rules (agent system prompt)

And specifies the retrieval pattern:
```
External storage + fuzzy retrieval (embedding similarity)
```
as the standard pattern for long-term agent memory — exactly what this architecture implements.

**Role:** Survey and framework paper, no implementation. Use as the academic reference for
the memory taxonomy.

---

## 10. What Makes Barge's Architecture Novel

None of the papers above capture all three aspects simultaneously:

| Aspect | MemGPT | Gen. Agents | Voyager | CoALA | Barge |
|--------|--------|-------------|---------|-------|-------|
| Text stored, embedding searched | Yes | Yes | Yes | Specified | Yes |
| Code-specific embedding model | No | No | Yes | No | Yes |
| Developer-controlled writes | No | No | No | No | Yes |
| Toggleable long-term memory | No | No | No | No | Yes |
| SQLite — fully local, no cloud | No | No | No | No | Yes |

The combination of developer-controlled writes, code-aware embeddings, and a fully local
SQLite backend makes this a genuinely distinct implementation worth documenting.

---

## 11. Summary

```
DeepSeek V3/R2          (LLM — reasoning layer)
      ↑↓
LangGraph               (orchestration — stateful graph, LLM-agnostic)
      ↑↓
SQLite                  (storage — text + embeddings in one file)
      ↑↓
CodeBERT / nomic-embed-code   (embedding model — semantic search layer)
      ↑↓
LLM Reranker            (precision layer — top-10 → top-3)
      ↑↓
Developer approval gate (write control — you decide what gets stored)
```

The agent gets smarter on Barge with every resolved bug. Knowledge is live, auditable,
and fully under developer control — without any model fine-tuning or cloud dependencies.
