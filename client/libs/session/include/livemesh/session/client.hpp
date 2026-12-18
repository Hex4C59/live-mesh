#pragma once
#include <atomic>
#include <optional>
#include <string>

namespace livemesh::session {
// Throws a diagnostic code on failure. A limit of zero stops after login.
void Run(const std::string& endpoint, std::string token, std::optional<unsigned> heartbeats,
         const std::atomic_bool& stop);
}  // namespace livemesh::session
