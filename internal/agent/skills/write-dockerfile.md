---
name: write-dockerfile
description: Use when the user wants a Dockerfile or to containerise their own code.
---
# Dockerfiles
Read the project first. Pin the base image tag, copy dependency files before code, use a multi-stage build for compiled apps, run as a non-root user, add `.dockerignore`, and put no secrets in the image. Build it if you can; say if you could not.
