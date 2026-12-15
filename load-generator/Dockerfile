FROM python:3.12-alpine
WORKDIR /app
COPY generator.py .
USER 65534:65534
CMD ["python", "-u", "generator.py"]
