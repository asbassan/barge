# Chatbot Architecture with Long-Term Memory for Barge

A design document describing how multi-turn conversation works alongside long-term memory
in a Barge chatbot agent — covering session management, memory retrieval, context
composition, and SQLite as the unified backend.

---

## 1. The Two Memory Tiers

```
SHORT-TERM (Session)              LONG-TERM (MemoryService)
─────────────────────             ──────────────────────────
Within one conversation           Across all conversations
Stored in session events + state  Stored in SQLite + embeddings
Cleared when session ends         Persists forever
Full conversation history         Key facts, preferences, patterns
```

| Property | Short-Term | Long-Term |
|---|---|---|
| Scope | One conversation | All conversations |
| Storage | `checkpoints` table (LangGraph) | `memories` table (your harness) |
| Managed by | LangGraph `SqliteSaver` | Your memory harness |
| Retrieved | Every turn — full history in context | Session start + relevant queries |
| Grows unboundedly | Yes — managed via summarization | Yes — managed via retrieval top-K |

---

## 2. How a Single Turn Works

Every user message goes through this pipeline:

```
User sends message: "which language should I use for this script?"
            ↓
Step 1: Retrieve long-term memories for this user
        search("language preferences", user_id="john", top_k=3)
        → "John prefers Python over JavaScript"
        → "John is working on Barge auth module"
            ↓
Step 2: Build full context
        ┌────────────────────────────────────────┐
        │ [System Prompt]                        │
        │ You are a helpful assistant for Barge  │
        │                                        │
        │ [Long-term memories — injected]        │
        │ Known about this user:                 │
        │ - Prefers Python over JavaScript       │
        │ - Working on Barge auth module         │
        │                                        │
        │ [Conversation history — this session]  │
        │ User: Hi, I need help with scripts     │
        │ Bot:  Sure, what are you building?     │
        │ User: Something for Barge auth         │
        │                                        │
        │ [Current message]                      │
        │ User: which language for script?       │
        └────────────────────────────────────────┘
            ↓
Step 3: LLM generates response
        "Since you prefer Python, here's a Python approach..."
            ↓
Step 4: Response + user message appended to session.events
            ↓
Step 5: Check if anything worth storing long-term
            ↓
Step 6: Return response to user
```

---

## 3. Multi-Turn Conversation Flow

### Within a Session

```
SESSION START
      ↓
Retrieve long-term memories → inject into system context
      ↓
Turn 1: User: "Hi, I'm John, I prefer Python"
        → LLM responds
        → stored in session.events
        → flag: "user stated preference" → queue for long-term storage
      ↓
Turn 2: User: "I'm working on the auth module"
        → LLM has [Turn 1 history] + [long-term memories] in context
        → responds
        → stored in session.events
      ↓
Turn 3: User: "I keep getting null pointer errors"
        → LLM has [Turn 1 + Turn 2 history] + [long-term memories]
        → long-term search: finds past null pointer resolutions
        → responds with accumulated knowledge
      ↓
Turn N: context window getting full
        → summarize older turns, keep recent ones
      ↓
SESSION END
      ↓
Extract key facts from this session → store to long-term
      ↓
NEXT SESSION STARTS — cycle repeats with richer long-term memory
```

### Across Sessions

```
Session 1: User introduces preferences, encounters bug
           → Key facts extracted and stored long-term at session end

Session 2: Agent retrieves session 1 memories at start
           → Already knows user preferences and past bugs
           → Conversation picks up with full prior context

Session N: Agent has accumulated knowledge from N-1 sessions
           → Context window stays same size
           → Long-term store grows but only top-K retrieved per turn
```

---

## 4. Context Composition Over Time

As conversations accumulate, the context stays constant in size — only the SQLite store grows:

```
Session 1 (new user)              Session 10 (experienced user)
─────────────────────             ──────────────────────────────
[System prompt]                   [System prompt]
[0 long-term memories]            [5 retrieved long-term memories]
[Current conversation]            [Current conversation]
─────────────────────             ──────────────────────────────
Same context window size          Same context window size
                                  Agent knows significantly more
```

The embedding similarity retrieval ensures context never grows beyond top-K — the agent
is as fast and cheap on session 100 as it was on session 1.

---

## 5. When to Write to Long-Term Memory

Developer controls the write trigger — nothing is stored automatically without a defined rule:

| Trigger | What gets stored | Memory type |
|---|---|---|
| User states a preference | "prefers Python over JavaScript" | Semantic |
| Bug successfully resolved | problem + root cause + solution + files | Episodic |
| Pattern identified | "auth bugs involve init order" | Semantic |
| Session ends | Summary of key facts from conversation | Semantic |
| Developer explicitly approves | Anything — most reliable gate | Any |

### Recommended Pattern: Approval Gate

```
Agent proposes: "Store this resolution to long-term memory?"
      ↓
Developer approves
      ↓
Harness writes to SQLite memories table
```

Prevents incorrect resolutions from polluting future retrievals. The agent gets smarter
only on verified knowledge.

---

## 6. Handling Context Window Limits Within a Session

Long conversations will eventually exceed the context window. Three strategies:

### Strategy 1 — Sliding Window
Keep only the last N turns, drop the oldest.

```
Keep: [Turn N-4, N-3, N-2, N-1, N]
Drop: [Turn 1, 2, 3 ... N-5]
```

Simple but lossy — early conversation context is permanently dropped.

### Strategy 2 — Summarization
Compress old turns into a summary paragraph, keep recent turns in full.

```
Turns 1-10  → "User introduced themselves, stated Python preference,
               encountered null pointer in auth middleware"  (1 paragraph)
Turns 11-15 → full text
Current turn → full text
```

Preserves gist of early conversation without token cost.

### Strategy 3 — Promote to Long-Term (Recommended for Barge)
Extract key facts from old turns before dropping them, store to long-term memory.

```
Turns 1-5 about to be dropped?
      ↓
Extract: "user prefers Python, working on auth module"
      ↓
Store to long-term memories table
      ↓
Safe to drop from context — nothing is lost, just moved
```

Most powerful strategy — information is never lost, just promoted from short-term to
long-term. Next session it gets retrieved if relevant.

---

## 7. Retrieval Architecture (Hybrid)

```
Query: "undefined variable in session handler"
      ↓
Step 1: Embedding model converts query → vector
        (fast, no LLM call, runs locally)
      ↓
Step 2: Cosine similarity against stored embeddings in SQLite
        "undefined variable" ≈ "null pointer exception"  (score: 0.94)
        Similarity is mathematical — learned from model training
      ↓
Step 3: Top-10 candidates retrieved (text from SQLite)
      ↓
Step 4: LLM reranker picks top-3 most contextually relevant
        (LLM reasoning applied only to small candidate set)
      ↓
Step 5: Top-3 memories injected into system context
```

The embedding model handles broad semantic matching. The LLM reranker applies precision
reasoning only on the small candidate set — keeping cost low.

---

## 8. Unified SQLite Backend

Everything lives in one file — session events, session state, and long-term memories.

### Schema

```
barge_agent.db
├── checkpoints        ← session events + state (LangGraph checkpointer)
├── writes             ← pending state writes (LangGraph internal)
└── memories           ← long-term memory store (your harness)
```

### Table Ownership

| Table | Owner | Your Access |
|---|---|---|
| `checkpoints` | LangGraph `SqliteSaver` | Hands-off — LangGraph manages |
| `writes` | LangGraph internal | Hands-off |
| `memories` | Your memory harness | Full control — schema, reads, writes |

### Setup

```python
from langgraph.checkpoint.sqlite import SqliteSaver
import sqlite3

DB_PATH = "barge_agent.db"

# Short-term — session events + state
# LangGraph creates and manages checkpoints table automatically
checkpointer = SqliteSaver.from_conn_string(DB_PATH)

# Long-term — your memory store
# Same file, separate table
conn = sqlite3.connect(DB_PATH)
conn.execute("""
    CREATE TABLE IF NOT EXISTS memories (
        id         INTEGER PRIMARY KEY,
        namespace  TEXT,        -- e.g. 'barge/bugs', 'barge/conventions'
        key        TEXT,        -- unique identifier for this memory
        content    TEXT,        -- full readable text
        embedding  BLOB,        -- vector for similarity search
        category   TEXT,        -- 'bug', 'convention', 'architecture', 'preference'
        created_at INTEGER      -- unix timestamp
    )
""")
```

### What Survives a Restart

| Data | Survives? | Location |
|---|---|---|
| Session events (conversation history) | Yes | `checkpoints` table |
| Session state (scratchpad) | Yes | `checkpoints` table |
| Long-term memories | Yes | `memories` table |
| In-context window | No | RAM — always ephemeral |

Kill the process, restart, and the agent resumes exactly where it left off — full
conversation history intact, all accumulated knowledge available.

---

## 9. LangGraph Implementation

```python
from langgraph.graph import StateGraph, MessagesState
from langgraph.checkpoint.sqlite import SqliteSaver
from sentence_transformers import SentenceTransformer
import sqlite3, numpy as np

DB_PATH = "barge_agent.db"
embed_model = SentenceTransformer("nomic-embed-code")

def retrieve_memories(user_id: str, query: str, top_k: int = 5) -> list[str]:
    query_vec = embed_model.encode(query)
    conn = sqlite3.connect(DB_PATH)
    rows = conn.execute(
        "SELECT content, embedding FROM memories WHERE namespace LIKE ?",
        (f"{user_id}/%",)
    ).fetchall()

    scored = []
    for content, emb_bytes in rows:
        stored_vec = np.frombuffer(emb_bytes, dtype=np.float32)
        score = np.dot(query_vec, stored_vec) / (
            np.linalg.norm(query_vec) * np.linalg.norm(stored_vec)
        )
        scored.append((score, content))

    scored.sort(reverse=True)
    return [content for _, content in scored[:top_k]]


def store_memory(user_id: str, category: str, key: str, content: str):
    vec = embed_model.encode(content).astype(np.float32)
    conn = sqlite3.connect(DB_PATH)
    conn.execute(
        "INSERT OR REPLACE INTO memories VALUES (NULL,?,?,?,?,?,strftime('%s','now'))",
        (f"{user_id}/{category}", key, content, vec.tobytes(), category)
    )
    conn.commit()


def chatbot_node(state: MessagesState, config: dict):
    user_id = config["configurable"]["user_id"]
    current_query = state["messages"][-1].content

    # Retrieve relevant long-term memories
    memories = retrieve_memories(user_id, current_query)

    # Build system context with memories injected
    system = f"""You are a helpful assistant for Barge.

What you know about this user:
{chr(10).join(f'- {m}' for m in memories) if memories else 'No prior context yet.'}"""

    # LLM call — gets system + full conversation history (short-term)
    response = llm.invoke([
        SystemMessage(system),
        *state["messages"]
    ])

    return {"messages": [response]}


# Build graph
builder = StateGraph(MessagesState)
builder.add_node("chatbot", chatbot_node)
builder.set_entry_point("chatbot")
builder.set_finish_point("chatbot")

# Attach SQLite checkpointer — handles session events + state automatically
checkpointer = SqliteSaver.from_conn_string(DB_PATH)
graph = builder.compile(checkpointer=checkpointer)


# Run a conversation turn
def chat(user_id: str, session_id: str, message: str) -> str:
    config = {
        "configurable": {
            "thread_id": session_id,   # identifies the session (short-term)
            "user_id": user_id         # identifies the user (long-term scope)
        }
    }
    result = graph.invoke(
        {"messages": [HumanMessage(message)]},
        config=config
    )
    return result["messages"][-1].content
```

---

## 10. Full Architecture Diagram

```
USER MESSAGE
      ↓
┌─────────────────────────────────────────────────────────┐
│                    LANGGRAPH RUNNER                     │
│                                                         │
│  1. Load session from checkpoints (short-term)          │
│     ↓                                                   │
│  2. Retrieve top-K memories from memories table         │
│     via embedding similarity (long-term)                │
│     ↓                                                   │
│  3. Build context:                                      │
│     [System Prompt]                                     │
│     [Long-term memories — top-K injected]               │
│     [Session events — conversation history]             │
│     [Current user message]                              │
│     ↓                                                   │
│  4. LLM generates response (DeepSeek V3/R2)             │
│     ↓                                                   │
│  5. Append turn to session.events → saved to            │
│     checkpoints table automatically                     │
│     ↓                                                   │
│  6. Approval gate: store anything long-term?            │
│     → write to memories table if yes                    │
└─────────────────────────────────────────────────────────┘
      ↓
RESPONSE TO USER

─────────────────────────────────────────────────────────
barge_agent.db
├── checkpoints   [Turn 1][Turn 2]...[Turn N]   ← grows per turn
└── memories      [bug_001][convention_001]...  ← grows per approval
─────────────────────────────────────────────────────────
```

---

## 11. Key Design Decisions

| Decision | Choice | Reason |
|---|---|---|
| Backend | Single SQLite file | Simple, portable, no external services |
| Short-term manager | LangGraph `SqliteSaver` | Automatic, handles serialization |
| Long-term manager | Custom harness | Full control over schema and writes |
| Embedding model | `nomic-embed-code` / `CodeBERT` | Code-aware semantic similarity |
| Write control | Developer approval gate | Prevents bad knowledge from polluting store |
| Context overflow | Promote to long-term | Nothing lost, just moved tiers |
| Retrieval | Hybrid: embedding top-10 → LLM rerank top-3 | Speed + precision |
| Memory toggle | State flag `memory_enabled` | Per-session or per-user control |
