#pragma once
#include "livemesh/session/client.hpp"
#include <windows.h>

namespace livemesh {
std::string Utf8(std::wstring_view value);

class Console final : public session::Interface {
public:
    std::optional<session::Command> ReadCommand() override;
    void Present(const session::Event& event) override;

private:
    std::optional<std::string> ReadLine();
    HANDLE input_ = GetStdHandle(STD_INPUT_HANDLE);
    std::wstring typed_;
    std::string buffered_;
};
}  // namespace livemesh
