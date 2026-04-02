#!/bin/bash

# 压力测试脚本
# 发送 500 个成功通知 + 100 个失败通知 + 50 个重试通知

BASE_URL="http://localhost:8080"
SUCCESS_COUNT=500
FAIL_COUNT=100
RETRY_COUNT=50

echo "=== 通知服务压力测试 ==="
echo "目标地址：$BASE_URL"
echo ""

# 记录开始时间
START_TIME=$(date +%s.%N)

# 发送成功通知
echo "发送 $SUCCESS_COUNT 个成功通知 (mock-success)..."
for i in $(seq 1 $SUCCESS_COUNT); do
    curl -s -X POST "$BASE_URL/api/v1/notifications" \
        -H "Content-Type: application/json" \
        -d "{\"vendorCode\":\"mock-success\",\"eventType\":\"stress_test\",\"bizKey\":\"stress-success-$i\",\"payload\":{\"index\":$i}}" > /dev/null
    if (( i % 100 == 0 )); then
        echo "  已发送：$i / $SUCCESS_COUNT"
    fi
done

# 发送失败通知
echo "发送 $FAIL_COUNT 个失败通知 (mock-fail)..."
for i in $(seq 1 $FAIL_COUNT); do
    curl -s -X POST "$BASE_URL/api/v1/notifications" \
        -H "Content-Type: application/json" \
        -d "{\"vendorCode\":\"mock-fail\",\"eventType\":\"stress_test\",\"bizKey\":\"stress-fail-$i\",\"payload\":{\"index\":$i}}" > /dev/null
    if (( i % 50 == 0 )); then
        echo "  已发送：$i / $FAIL_COUNT"
    fi
done

# 发送重试通知
echo "发送 $RETRY_COUNT 个重试通知 (mock-retry)..."
for i in $(seq 1 $RETRY_COUNT); do
    curl -s -X POST "$BASE_URL/api/v1/notifications" \
        -H "Content-Type: application/json" \
        -d "{\"vendorCode\":\"mock-retry\",\"eventType\":\"stress_test\",\"bizKey\":\"stress-retry-$i\",\"payload\":{\"index\":$i}}" > /dev/null
    if (( i % 25 == 0 )); then
        echo "  已发送：$i / $RETRY_COUNT"
    fi
done

# 记录结束时间
END_TIME=$(date +%s.%N)
ELAPSED=$(echo "$END_TIME - $START_TIME" | bc)

echo ""
echo "=== 测试完成 ==="
echo "总请求数：$((SUCCESS_COUNT + FAIL_COUNT + RETRY_COUNT))"
echo "耗时：${ELAPSED}秒"
echo "平均请求速率：$(echo "scale=2; (SUCCESS_COUNT + FAIL_COUNT + RETRY_COUNT) / $ELAPSED" | bc) req/s"
echo ""

# 等待处理
echo "等待 30 秒让 Worker 处理..."
sleep 30

# 查询结果
echo "=== 当前指标 ==="
curl -s "$BASE_URL/metrics" | grep notification_
