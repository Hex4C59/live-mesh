#include <gtest/gtest.h>

// 构建骨架的冒烟测试：证明 GTest 已正确链接、测试发现链路可用。
// 后续增量按模块拆分测试文件，本用例保留作为基线。
TEST(BuildSkeleton, TestFrameworkIsWired) {
    EXPECT_EQ(2 + 2, 4);
}
