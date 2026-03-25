
[![Go Reference](https://pkg.go.dev/badge/gitlab.oit.duke.edu/cy240/ece566-project.svg)](https://pkg.go.dev/gitlab.oit.duke.edu/cy240/ece566-project)

# godoc

```
godoc -http=:8080 -index


http://localhost:8080/pkg/gitlab.oit.duke.edu/cy240/ece566-project/
```


# Test on minio
```

./minio server ece566-project/test_data/ --address ":9000" --console-address ":9001"

./mc alias set myminio http://127.0.0.1:9000 minioadmin minioadmin

./mc cp test.txt myminio/test-bucket/a/b



go build -o myfs main.go

<REMOVED_AWS_ACCESS_KEY_ID>=minioadmin \
<REMOVED_AWS_SECRET_ACCESS_KEY>=minioadmin \
AWS_DEFAULT_REGION=us-east-1 \
./myfs -bucket test-bucket -mountpoint ./mnt -endpoint http://localhost:9000
```