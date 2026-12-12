# CeesarCode: Unified Multi-Language Coding Judge

> An end-to-end, LeetCode/CodeSignal-style coding judge you can run locally or in production. Every submission runs in a throwaway Docker sandbox. Features AI-powered question generation, pair programming assistant, and comprehensive web research.

## 🚀 Quick Start

Requires **Docker only**. Nothing else needs to be installed on the host.

```bash
git clone https://github.com/ceesartech/CeesarCode.git
cd CeesarCode
make start
```

Open `http://localhost:8080`.

`make start` builds the language sandbox image, then starts the stack. It is published to
`127.0.0.1` only, so it is not reachable from the network.

Other commands: `make stop`, `make logs`, `make test`, `make verify-sandbox`.

Every submission compiles and runs inside a throwaway container with no network, a
read-only root filesystem, a memory cap, and a wall-clock timeout. See
**[docs/SANDBOX.md](./docs/SANDBOX.md)** for the isolation model and its limits.

## 🌟 What's New

### Interview Mode
A timed, server-owned interview session over the same sandbox the judge uses.
- **Four role tracks**: Software Engineering, Machine Learning Engineering, Quant Research, Quant Development
- **Server-owned clock**: the deadline is stamped on first start and a reload cannot reset it
- **Frozen artifacts**: finishing a round freezes the latest saved draft, and a finish after the deadline still freezes the last draft
- **Private fixtures**: assessment test cases live outside the practice problem API, and judge output is redacted so the candidate never sees expected output
- **Evidence-based report**: each round scores 50% outcome, 30% reasoning, 20% verification, and missing evidence is reported as pending rather than zero

Open the app and click **Interview Mode**, or see [docs/INTERVIEW-FORMAT.md](docs/INTERVIEW-FORMAT.md) for the design and [docs/BACKEND_API.md](docs/BACKEND_API.md) for the API.

### AI Pair Programming Agent
An intelligent coding assistant that helps you:
- **Write Code**: Get implementation suggestions for algorithms and features
- **Review Code**: Receive feedback on code quality and best practices
- **Debug**: Identify and fix bugs with AI-powered analysis
- **System Design**: Discuss architecture, tradeoffs, and scalability

### Gamma Environment
A pre-production environment for testing:
- Mirrors production configuration
- Runs on low-cost cloud infrastructure
- Perfect for integration testing and demos

### Modern UI with Chakra UI
- Updated component library for consistency
- Improved dark/light mode support
- Better accessibility

## 📚 Documentation

### Quick Links

- **[Getting Started Guide](./docs/README.md#quick-start)** - Setup and installation
- **[Features Overview](./docs/FEATURES.md)** - Complete feature list
- **[Project Structure](./docs/PROJECT_STRUCTURE.md)** - Directory organization
- **[Production Deployment](./docs/PRODUCTION_DEPLOYMENT.md)** - Deployment guide

### Core Components

- **[Backend API](./docs/BACKEND_API.md)** - Complete API documentation
- **[Frontend UI](./docs/UI-OVERVIEW.md)** - UI components and features
- **[AI Question Generation](./docs/AI_QUESTION_GENERATION.md)** - AI-powered question generation
- **[Pair Programming Agent](./docs/PAIR-AGENT.md)** - AI pair programming & system design

### Environment & Deployment

- **[Gamma Architecture](./docs/ARCHITECTURE-GAMMA.md)** - Pre-production environment guide
- **[Language Setup](./docs/LANGUAGE_SETUP.md)** - Install programming languages
- **[AI Setup](./docs/AI_SETUP.md)** - Configure AI providers

## ✨ Key Features

- **🤝 AI Pair Programming** - Interactive coding assistant (Gemini/OpenAI/Claude)
- **📐 System Design Partner** - Architecture discussions and tradeoff analysis
- **💻 Professional Code Editor** - Monaco Editor with IntelliSense and autocomplete
- **🖥️ Terminal Output** - xterm.js terminal emulator with ANSI color support
- **🤖 AI Question Generator** - Generate unique interview questions with web research
- **🌐 Comprehensive Web Search** - 12 concurrent searches for detailed position information
- **💻 Multi-Language Support** - 14+ programming languages
- **🎯 Real Code Execution** - Actual compilation and execution in a throwaway Docker container per submission (no network, read-only filesystem, memory and time caps)
- **📝 Custom Problem Creation** - Create your own problems via UI
- **📊 Test Case Management** - View, edit, and manage test cases
- **📁 File Upload System** - Upload datasets for ML/Data Science
- **📓 Jupyter Mode** - Interactive cell-based coding with Python
- **🌙 Dark Mode** - Beautiful dark/light theme support
- **📐 Optimized Layout** - Full browser window utilization

## 🏗️ Architecture

```
┌─────────────────────────────────────────────────────┐
│                    Frontend (React)                  │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐  │
│  │   Monaco    │  │  xterm.js   │  │  Excalidraw │  │
│  │   Editor    │  │  Terminal   │  │  Canvas     │  │
│  └─────────────┘  └─────────────┘  └─────────────┘  │
└───────────────────────┬─────────────────────────────┘
                        │
                        ▼
┌─────────────────────────────────────────────────────┐
│                   Backend (Go)                       │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐  │
│  │   Problem   │  │     AI      │  │    Pair     │  │
│  │   Manager   │  │  Generator  │  │   Agent     │  │
│  └─────────────┘  └─────────────┘  └─────────────┘  │
└───────────────────────┬─────────────────────────────┘
                        │
          ┌─────────────┴─────────────┐
          ▼                           ▼
┌─────────────────┐         ┌─────────────────┐
│  Executor (Rust)│         │  AI Providers   │
│  Docker sandbox │         │  Gemini/OpenAI  │
└─────────────────┘         │  Claude         │
                            └─────────────────┘
```

## 🔧 Environments

One Docker Compose stack, started with `make start`. The port is published to `127.0.0.1`
only. Point `CQ_PUBLISH` at another interface if you deliberately need remote access; the
server then also needs `CQ_INTERVIEWER_TOKEN` and HTTPS, either `CQ_TLS_CERT` and
`CQ_TLS_KEY` or `CQ_BEHIND_TLS_PROXY=1` behind a trusted proxy. See
[Access and Hardening](docs/BACKEND_API.md#access-and-hardening).

| Environment | Purpose | Start Command |
|------------|---------|---------------|
| **Local / prod** | Everything | `make start` |
| **Dev (hot reload)** | Frontend iteration | `cd src/frontend && npm run dev` |

## 🛠️ Tech Stack

- **Frontend**: React 18, Vite, Chakra UI, Monaco Editor, xterm.js
- **Backend**: Go 1.22+
- **Executor**: Rust (sandboxed code execution)
- **AI Providers**: Google Gemini, OpenAI GPT, Anthropic Claude
- **Languages**: Python, C++, Java, JavaScript, TypeScript, Go, Rust, and more
- **Editor**: Monaco Editor (same as VS Code)
- **Terminal**: xterm.js (professional terminal emulator)

## 🤖 AI Configuration

Set up AI providers for question generation and pair programming:

```bash
# Option 1: Use setup script
./scripts/setup-ai.sh

# Option 2: Set environment variables
export GEMINI_API_KEY="your-key"    # Free tier available
export OPENAI_API_KEY="your-key"    # GPT-4o-mini
export ANTHROPIC_API_KEY="your-key" # Claude 3.5
```

## 📦 Installation

```bash
# Prerequisites: Go 1.22+, Node.js 20+, Rust

# 1. Clone the repository
git clone https://github.com/ceesartech/CeesarCode.git
cd CeesarCode

# 2. Start development mode
./scripts/start-dev.sh

# 3. Open http://localhost:5173
```

See [docs/README.md](./docs/README.md) for detailed installation instructions.

## 🤝 Contributing

Contributions welcome! Please read the documentation first to understand the architecture.

### Development Workflow

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Test in gamma environment
5. Submit a pull request

## 📄 License

No License

---

For detailed information, see the [Documentation Index](./docs/README.md).
