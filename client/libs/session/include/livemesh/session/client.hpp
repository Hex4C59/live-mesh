#pragma once
#include "livemesh/session/session.hpp"
#include <atomic>
#include <optional>
#include <string>

namespace livemesh::session {
class Interface {
public:
    virtual ~Interface() = default;
    virtual std::optional<Command> ReadCommand() = 0;
    virtual void Present(const Event& event) = 0;
};

// Throws a diagnostic code on failure. A limit of zero stops after login.
void Run(const std::string& endpoint, std::string token, std::optional<unsigned> heartbeats,
         const std::atomic_bool& stop, Interface& ui);
}  // namespace livemesh::session
