## 1. 启动 MinIO

```bash
./minio server ./test_data --address ":9000" --console-address ":9001"
```

启动后访问：

* API: http://127.0.0.1:9000
* WebUI: http://127.0.0.1:9001
* 用户名 / 密码：`minioadmin / minioadmin`

---

## 2. 配置 mc（MinIO 客户端）

```bash
./mc alias set myminio http://127.0.0.1:9000 minioadmin minioadmin
```

---

## 3. 创建 bucket 并上传测试数据

```bash
./mc mb myminio/test-bucket
echo "hello world" > test.txt
./mc cp test.txt myminio/test-bucket/a/b/0
```


## 4. 编译程序

```bash
go build -o myfs main.go
```

---

## 5. 创建挂载目录和缓存目录

```bash
mkdir -p ./mnt
mkdir -p ./cache
```

---

## 6. 设置 MinIO 认证信息

```bash
export <REMOVED_AWS_ACCESS_KEY_ID>=minioadmin
export <REMOVED_AWS_SECRET_ACCESS_KEY>=minioadmin
export AWS_DEFAULT_REGION=us-east-1
```

---

## 7. 启动文件系统

```bash
./myfs \
  -bucket test-bucket \
  -mountpoint ./mnt \
  -cache ./cache \
  -cache-capacity-mb 1 \
  -endpoint http://127.0.0.1:9000
```

---

## 8. 验证挂载

```bash
ls ./mnt
ls ./mnt/a
cat ./mnt/a/b
```

expected：

```text
a
b
hello world
```

---

# 新增功能说明（LRU Cache + Eviction）

本项目在缓存层新增以下功能：

## 1. Cache Storage Management

* 支持设置缓存上限(MB)- DefaultMaxCacheBytes

```bash
-cache-capacity-mb <size>
```

---

## 2. LRU（Least Recently Used）策略

* 每个 block 按访问顺序维护
* 最近访问 → 放在前面
* 最久未使用 → 优先淘汰

---

## 3. 自动淘汰（Eviction）

当缓存超过容量时：

### 优先策略

1. 优先淘汰 **clean block**
2. 若必须淘汰 dirty block：

   * 先 flush 到 S3/MinIO
   * 再删除本地缓存

---

## 4. 写回机制（Write-back）

* 写操作先写入 SSD cache
* 标记为 dirty
* 在 flush 或 eviction 时写回 S3

---

# 功能验证

## 1. 写入测试

```bash
echo "new content" > ./mnt/a/b
cat ./mnt/a/b
```

---

## 2. 验证写回

```bash
./mc cat myminio/test-bucket/a/b/0
```

---

## 3. 触发 LRU Eviction

设置小缓存（1MB）后：

```bash
dd if=/dev/zero of=./mnt/bigfile bs=256K count=8
```

作用：

* 写入 2MB 数据
* 超过缓存限制
* 触发 eviction

---

# 测试（单元测试）

```bash
go test ./cache -v
go test ./... -v
```

重点测试：

* cache hit/miss
* dirty block
* flush
* LRU eviction
* clean vs dirty eviction 策略

---

# Functionalities：

* FUSE 文件系统接口
* MinIO/S3 后端存储
* SSD 本地缓存
* LRU 缓存替换策略
* 自动容量管理与淘汰
* Dirty block 写回机制
